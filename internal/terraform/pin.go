package terraform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	goversion "github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// PinChange is one module source that follows a moving reference: a git
// tag or branch, or a range of registry versions.
type PinChange struct {
	// File is the file of the module call, relative to the scanned root.
	File   string `json:"file"`
	Line   int    `json:"line"`
	Module string `json:"module"`
	// Attr is the argument that changes: source or version.
	Attr string `json:"attribute"`
	From string `json:"from"`
	To   string `json:"to"`
	// Why says what the old value followed.
	Why string `json:"why"`
	// Note names a further change, such as a removed depth parameter.
	Note string `json:"note,omitempty"`
}

// PinPlan is what pinning a workspace changes and what it cannot pin.
type PinPlan struct {
	Changes []PinChange `json:"changes"`
	// Skipped names module calls that cannot be pinned, with the reason.
	Skipped []string `json:"skipped,omitempty"`
	// Pinned counts module calls already pinned to a commit or a version.
	Pinned int `json:"pinned"`
	// Locks names lock files with checksums for fewer platforms than asked.
	Locks []LockGap `json:"locks,omitempty"`
	// LockErrors names lock files that cannot be checked.
	LockErrors []LockError `json:"lock_errors,omitempty"`
}

// LockGap is a lock file whose providers have checksums for fewer
// platforms than a team needs.
type LockGap struct {
	File      string   `json:"file"`
	Providers []string `json:"providers"`
}

// LockError is a lock file that cannot be checked: it does not parse, or
// a provider's hashes are not a list of checksums. terraform init rejects
// such a file too.
type LockError struct {
	File     string   `json:"file"`
	Problems []string `json:"problems"`
}

var (
	shaRE        = regexp.MustCompile(`^[0-9a-f]{40}$`)
	exactVersion = regexp.MustCompile(`^=?\s*v?\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
)

// GitResolver turns a git URL and a ref (empty: the default branch) into a
// commit.
type GitResolver func(ctx context.Context, url, ref string) (string, error)

// LsRemote resolves refs with git ls-remote: a tag (an annotated tag's
// commit, not the tag object), a branch or HEAD.
func LsRemote(ctx context.Context, url, ref string) (string, error) {
	want := ref
	if want == "" {
		want = "HEAD"
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-remote", "--", url, want, want+"^{}")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git ls-remote %s: %v", url, err)
	}
	var tag, peeled, branch, head string
	for _, line := range strings.Split(string(out), "\n") {
		sha, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || !shaRE.MatchString(sha) {
			continue
		}
		switch {
		case name == "refs/tags/"+want+"^{}":
			peeled = sha
		case name == "refs/tags/"+want:
			tag = sha
		case name == "refs/heads/"+want:
			branch = sha
		case name == "HEAD" && want == "HEAD":
			head = sha
		}
	}
	for _, s := range []string{peeled, tag, branch, head} {
		if s != "" {
			return s, nil
		}
	}
	return "", fmt.Errorf("%s has no tag or branch %q", url, want)
}

// gitSource splits a git module source into the URL git understands, the
// ref and where the ref sits. ok is false for other sources.
func gitSource(src string) (gitURL, ref string, ok bool) {
	s := src
	switch {
	case strings.HasPrefix(s, "git::"):
		s = strings.TrimPrefix(s, "git::")
	case strings.HasPrefix(s, "github.com/"), strings.HasPrefix(s, "bitbucket.org/"):
		s = "https://" + s
	case strings.HasPrefix(s, "git@"):
	default:
		return "", "", false
	}
	query := ""
	if i := strings.Index(s, "?"); i >= 0 {
		s, query = s[:i], s[i+1:]
	}
	// A subdirectory after // is not part of the repository URL; the
	// scheme's // is.
	if i := strings.Index(s, "://"); i >= 0 {
		if j := strings.Index(s[i+3:], "//"); j >= 0 {
			s = s[:i+3+j]
		}
	} else if j := strings.Index(s, "//"); j >= 0 {
		s = s[:j]
	}
	if strings.HasPrefix(src, "github.com/") && !strings.HasSuffix(s, ".git") {
		s += ".git"
	}
	if vals, err := url.ParseQuery(query); err == nil {
		ref = vals.Get("ref")
	}
	return s, ref, true
}

// withRef sets the ref of a git module source to a commit, keeping the
// subdirectory and the other parameters. A shallow clone (depth above 0)
// takes the ref as a branch or tag name, and terraform init fails on a
// commit, so such a depth parameter is removed and returned as dropped.
func withRef(src, sha string) (out, dropped string) {
	base, query, _ := strings.Cut(src, "?")
	var params []string
	set := false
	for _, p := range strings.Split(query, "&") {
		key, val, _ := strings.Cut(p, "=")
		switch {
		case p == "":
			continue
		case key == "ref":
			if !set {
				params = append(params, "ref="+sha)
				set = true
			}
			continue
		case key == "depth" && shallow(val):
			dropped = p
			continue
		}
		params = append(params, p)
	}
	if !set {
		params = append(params, "ref="+sha)
	}
	return base + "?" + strings.Join(params, "&"), dropped
}

// shallow reports whether a depth parameter asks for a shallow clone; the
// git getter ignores a value that is not a whole number.
func shallow(depth string) bool {
	if v, err := url.QueryUnescape(depth); err == nil {
		depth = v
	}
	n, err := strconv.Atoi(depth)
	return err == nil && n > 0
}

// depthNote says why a depth parameter was removed.
func depthNote(dropped string) string {
	return dropped + " removed: a shallow clone takes a branch or tag name, and terraform init cannot clone a commit with it"
}

// PlanPins finds the module calls of the root modules in ws that follow a
// moving reference: git sources on a tag, a branch or no ref, and registry
// modules with a version range. Git refs are resolved to commits with
// resolve, registry ranges to the newest matching version (the one init
// installed, when the module is initialized). Child modules keep their
// ranges: their callers decide.
func PlanPins(ctx context.Context, ws *Workspace, reg *Registry, resolve GitResolver) *PinPlan {
	plan := &PinPlan{}
	installed := map[string]map[string]installedModule{} // module dir -> call key -> what init installed
	for _, m := range ws.Modules {
		if !m.Root {
			continue
		}
		for _, c := range m.ModuleCalls {
			where := fmt.Sprintf("module %q in %s", c.Name, displayRel(m.Rel))
			rel := filepath.ToSlash(filepath.Join(m.Rel, c.File))
			if gitURL, ref, ok := gitSource(c.Source); ok {
				if shaRE.MatchString(ref) {
					// A commit with a shallow clone fails in init: drop the depth.
					if to, dropped := withRef(c.Source, ref); dropped != "" {
						plan.Changes = append(plan.Changes, PinChange{File: rel, Line: c.Line, Module: c.Name, Attr: "source", From: c.Source, To: to,
							Why: "commit " + ref[:7] + " with " + dropped, Note: depthNote(dropped)})
						continue
					}
					plan.Pinned++
					continue
				}
				sha, err := resolve(ctx, gitURL, ref)
				if err != nil {
					plan.Skipped = append(plan.Skipped, where+": "+err.Error())
					continue
				}
				why := "the default branch"
				if ref != "" {
					why = "ref " + ref
				}
				to, dropped := withRef(c.Source, sha)
				ch := PinChange{File: rel, Line: c.Line, Module: c.Name, Attr: "source", From: c.Source, To: to, Why: why}
				if dropped != "" {
					ch.Why += " with " + dropped
					ch.Note = depthNote(dropped)
				}
				plan.Changes = append(plan.Changes, ch)
				continue
			}
			if !registrySrc.MatchString(c.Source) {
				continue
			}
			version := strings.TrimSpace(c.Version)
			if exactVersion.MatchString(version) {
				plan.Pinned++
				continue
			}
			if installed[m.Dir] == nil {
				installed[m.Dir] = installedModules(m.Dir)
			}
			// What init installed counts only while the call still names
			// the same module and a version that meets its constraint:
			// after an edit without a new init, it is a stale answer.
			to, stale := "", ""
			if inst, ok := installed[m.Dir][c.Name]; ok {
				switch {
				case !sameRegistrySource(inst.Source, c.Source):
					stale = fmt.Sprintf("init installed it from %q, not from %q", inst.Source, c.Source)
				case !meets(inst.Version, version):
					stale = fmt.Sprintf("init installed version %s, which does not match %q", inst.Version, version)
				default:
					to = inst.Version
				}
			}
			if to == "" {
				reason := fmt.Sprintf("no version matches %q", version)
				if reg != nil {
					parts := strings.Split(strings.SplitN(c.Source, "//", 2)[0], "/")
					vs, err := reg.ModuleVersions(ctx, parts[0], parts[1], parts[2])
					if err != nil {
						reason = err.Error()
					}
					to = newestMatching(vs, version)
				} else if stale != "" {
					reason = "no registry to ask"
				}
				if to == "" {
					if stale != "" {
						reason += " (" + stale + "; run terraform init again)"
					}
					plan.Skipped = append(plan.Skipped, where+": "+reason)
					continue
				}
			}
			why := "any version"
			if version != "" {
				why = "versions " + version
			}
			plan.Changes = append(plan.Changes, PinChange{File: rel, Line: c.Line, Module: c.Name, Attr: "version", From: version, To: to, Why: why})
		}
	}
	sort.Slice(plan.Changes, func(i, j int) bool {
		if plan.Changes[i].File != plan.Changes[j].File {
			return plan.Changes[i].File < plan.Changes[j].File
		}
		return plan.Changes[i].Line < plan.Changes[j].Line
	})
	return plan
}

// installedModule is what init installed for a registry module call.
type installedModule struct {
	// Source is the module's address with its registry host, as
	// .terraform/modules/modules.json records it.
	Source, Version string
}

// installedModules reads what init installed for a module's registry
// module calls, by call name.
func installedModules(dir string) map[string]installedModule {
	out := map[string]installedModule{}
	data, err := os.ReadFile(filepath.Join(dir, ".terraform", "modules", "modules.json"))
	if err != nil {
		return out
	}
	var manifest struct {
		Modules []struct {
			Key, Source, Version string
		}
	}
	if json.Unmarshal(data, &manifest) != nil {
		return out
	}
	for _, e := range manifest.Modules {
		if e.Version != "" && !strings.Contains(e.Key, ".") {
			out[e.Key] = installedModule{Source: e.Source, Version: e.Version}
		}
	}
	return out
}

// sameRegistrySource reports whether a source from the module manifest
// names the registry module of a call's source. The manifest adds the
// registry host; namespace, name and provider compare without case, a
// subdirectory with it.
func sameRegistrySource(installed, call string) bool {
	instPkg, instSub, _ := strings.Cut(strings.TrimPrefix(installed, "registry.terraform.io/"), "//")
	callPkg, callSub, _ := strings.Cut(strings.TrimPrefix(call, "registry.terraform.io/"), "//")
	return instPkg != "" && strings.EqualFold(instPkg, callPkg) && instSub == callSub
}

// newestMatching returns the newest version that meets the constraint and
// is not a pre-release unless the constraint names one.
func newestMatching(versions []string, constraint string) string {
	var best *goversion.Version
	for _, s := range versions {
		v, err := goversion.NewVersion(s)
		if err != nil || (v.Prerelease() != "" && !strings.Contains(constraint, "-")) {
			continue
		}
		if !meets(s, constraint) {
			continue
		}
		if best == nil || v.GreaterThan(best) {
			best = v
		}
	}
	if best == nil {
		return ""
	}
	return best.Original()
}

// ApplyPins writes the changes into the files below root. Each changed
// argument keeps a comment with what it followed before. A module block
// that gets a new argument is laid out as terraform fmt does, and a
// single-line block is written on several lines, since it may hold one
// argument only. Every changed file is parsed again and its new values
// checked before any file is written: on an error no file changes.
func ApplyPins(root string, changes []PinChange) error {
	byFile := map[string][]PinChange{}
	var files []string
	for _, c := range changes {
		if _, ok := byFile[c.File]; !ok {
			files = append(files, c.File)
		}
		byFile[c.File] = append(byFile[c.File], c)
	}
	sort.Strings(files)
	out := make([][]byte, len(files))
	for i, file := range files {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			return err
		}
		if out[i], err = pinFile(file, src, byFile[file]); err != nil {
			return fmt.Errorf("%w; no file was changed", err)
		}
	}
	for i, file := range files {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(file)), out[i], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// pinFile returns the source of a file with the changes to its module
// calls, after checking that it parses and holds the new values.
func pinFile(name string, src []byte, cs []PinChange) ([]byte, error) {
	f, diags := hclsyntax.ParseConfig(src, name, hcl.InitialPos)
	if diags.HasErrors() {
		return nil, fmt.Errorf("%s: %s", name, diags.Error())
	}
	nl := "\n"
	if bytes.Contains(src, []byte("\r\n")) {
		nl = "\r\n"
	}
	type edit struct {
		start, end int
		text       string
	}
	var blocks []edit // the new text of each changed module block
	for _, b := range f.Body.(*hclsyntax.Body).Blocks {
		if b.Type != "module" || len(b.Labels) != 1 {
			continue
		}
		var edits []edit
		added := false
		for _, c := range cs {
			if c.Module != b.Labels[0] {
				continue
			}
			comment := " # was " + c.Why
			if a := b.Body.Attributes[c.Attr]; a != nil {
				r := a.Expr.Range()
				text := hclString(c.To)
				// A comment already on the line stays the only one.
				rest, _, _ := bytes.Cut(src[r.End.Byte:], []byte("\n"))
				if len(bytes.TrimSpace(rest)) == 0 {
					text += comment
				}
				edits = append(edits, edit{r.Start.Byte, r.End.Byte, text})
				continue
			}
			s := b.Body.Attributes["source"]
			if s == nil {
				return nil, fmt.Errorf("%s: module %q has no source", name, c.Module)
			}
			line := c.Attr + " = " + hclString(c.To) + comment + nl
			added = true
			if b.OpenBraceRange.Start.Line == b.CloseBraceRange.Start.Line {
				// A single-line block: its argument and the new one get
				// lines of their own.
				inner := strings.TrimSpace(string(src[b.OpenBraceRange.End.Byte:b.CloseBraceRange.Start.Byte]))
				edits = append(edits, edit{b.OpenBraceRange.End.Byte, b.CloseBraceRange.Start.Byte, nl + inner + nl + line})
				continue
			}
			// The line after source, past a comment that ends its line.
			at := s.SrcRange.End.Byte
			if i := bytes.IndexByte(src[at:], '\n'); i >= 0 {
				at += i + 1
			} else {
				at = len(src)
			}
			edits = append(edits, edit{at, at, line})
		}
		if len(edits) == 0 {
			continue
		}
		sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
		start, end := b.Range().Start.Byte, b.Range().End.Byte
		text := string(src[start:end])
		for _, e := range edits {
			text = text[:e.start-start] + e.text + text[e.end-start:]
		}
		if added {
			text = string(hclwrite.Format([]byte(text)))
		}
		blocks = append(blocks, edit{start, end, text})
	}
	out := string(src)
	for i := len(blocks) - 1; i >= 0; i-- {
		out = out[:blocks[i].start] + blocks[i].text + out[blocks[i].end:]
	}
	g, diags := hclsyntax.ParseConfig([]byte(out), name, hcl.InitialPos)
	if diags.HasErrors() {
		return nil, fmt.Errorf("%s would not parse after pinning: %s", name, diags.Error())
	}
	for _, c := range cs {
		if got, ok := moduleArg(g, c.Module, c.Attr); !ok || got != c.To {
			return nil, fmt.Errorf("%s: module %q would not have %s = %q after pinning", name, c.Module, c.Attr, c.To)
		}
	}
	return []byte(out), nil
}

// moduleArg returns the string value of a module call's argument.
func moduleArg(f *hcl.File, module, attr string) (string, bool) {
	for _, b := range f.Body.(*hclsyntax.Body).Blocks {
		if b.Type != "module" || len(b.Labels) != 1 || b.Labels[0] != module {
			continue
		}
		a := b.Body.Attributes[attr]
		if a == nil {
			return "", false
		}
		v, diags := a.Expr.Value(nil)
		if diags.HasErrors() || !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
			return "", false
		}
		return v.AsString(), true
	}
	return "", false
}

// LockGaps finds lock files of root modules with providers whose
// checksums cover fewer platforms than wanted: no zh checksums (from the
// registry's signed list, which covers every platform) and fewer h1
// checksums than platforms. That happens when providers came from a cache
// or mirror, and terraform init on another platform then fails its
// checksum check. Lock files that cannot be read, do not parse or hold
// hashes that are not checksums are returned as errors, never as fine.
func LockGaps(ws *Workspace, platforms int) ([]LockGap, []LockError) {
	var gaps []LockGap
	var bad []LockError
	for _, m := range ws.Modules {
		if !m.Root {
			continue
		}
		rel := filepath.ToSlash(filepath.Join(m.Rel, ".terraform.lock.hcl"))
		src, err := os.ReadFile(filepath.Join(m.Dir, ".terraform.lock.hcl"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			bad = append(bad, LockError{File: rel, Problems: []string{err.Error()}})
			continue
		}
		f, diags := hclsyntax.ParseConfig(src, rel, hcl.InitialPos)
		if diags.HasErrors() {
			var problems []string
			for _, d := range diags {
				if d.Severity == hcl.DiagError {
					problems = append(problems, diagText(d))
				}
			}
			bad = append(bad, LockError{File: rel, Problems: problems})
			continue
		}
		var short, problems []string
		for _, b := range f.Body.(*hclsyntax.Body).Blocks {
			if b.Type != "provider" || len(b.Labels) != 1 {
				continue
			}
			name := strings.TrimPrefix(b.Labels[0], "registry.terraform.io/")
			h1, zh, invalid := countHashes(b.Body.Attributes["hashes"])
			for _, p := range invalid {
				problems = append(problems, fmt.Sprintf("%s (provider %q)", p, name))
			}
			if len(invalid) == 0 && zh == 0 && h1 < platforms {
				short = append(short, name)
			}
		}
		if len(problems) > 0 {
			bad = append(bad, LockError{File: rel, Problems: problems})
		}
		if len(short) > 0 {
			sort.Strings(short)
			gaps = append(gaps, LockGap{File: rel, Providers: short})
		}
	}
	return gaps, bad
}

// countHashes counts the h1 and zh checksums of a provider's hashes
// argument and names, with their lines, what terraform init rejects in
// it: a value that is not a list, and entries that are not literal
// strings of the form scheme:value, such as numbers and nulls.
func countHashes(a *hclsyntax.Attribute) (h1, zh int, invalid []string) {
	if a == nil {
		return 0, 0, nil
	}
	list, ok := a.Expr.(*hclsyntax.TupleConsExpr)
	if !ok {
		return 0, 0, []string{fmt.Sprintf("line %d: hashes is not a list", a.Expr.Range().Start.Line)}
	}
	for _, x := range list.Exprs {
		line := x.Range().Start.Line
		v, diags := x.Value(nil)
		switch {
		case diags.HasErrors() || !v.IsWhollyKnown():
			invalid = append(invalid, fmt.Sprintf("line %d: a hash is not a literal string", line))
			continue
		case v.IsNull():
			invalid = append(invalid, fmt.Sprintf("line %d: a hash is null", line))
			continue
		case v.Type() != cty.String:
			invalid = append(invalid, fmt.Sprintf("line %d: a hash is a %s, not a string", line, v.Type().FriendlyName()))
			continue
		}
		s := v.AsString()
		switch {
		case strings.HasPrefix(s, "h1:"):
			h1++
		case strings.HasPrefix(s, "zh:"):
			zh++
		case strings.Index(s, ":") < 1:
			invalid = append(invalid, fmt.Sprintf("line %d: hash %q does not start with a scheme such as h1:", line, s))
		}
	}
	return h1, zh, invalid
}

// diagText is a parse error of a lock file without the file name, which
// the report gives once.
func diagText(d *hcl.Diagnostic) string {
	msg := d.Summary
	if d.Detail != "" {
		msg += ": " + strings.TrimSuffix(d.Detail, ".")
	}
	if d.Subject != nil {
		msg = fmt.Sprintf("line %d: %s", d.Subject.Start.Line, msg)
	}
	return msg
}
