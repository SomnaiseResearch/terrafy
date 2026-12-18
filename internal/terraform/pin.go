package terraform

import (
	"context"
	"encoding/json"
	"fmt"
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
}

// LockGap is a lock file whose providers have checksums for fewer
// platforms than a team needs.
type LockGap struct {
	File      string   `json:"file"`
	Providers []string `json:"providers"`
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
// argument keeps a comment with what it followed before.
func ApplyPins(root string, changes []PinChange) error {
	byFile := map[string][]PinChange{}
	for _, c := range changes {
		byFile[c.File] = append(byFile[c.File], c)
	}
	for file, cs := range byFile {
		path := filepath.Join(root, filepath.FromSlash(file))
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, diags := hclsyntax.ParseConfig(src, file, hcl.InitialPos)
		if diags.HasErrors() {
			return fmt.Errorf("%s: %s", file, diags.Error())
		}
		type edit struct {
			start, end int
			text       string
			comment    string
		}
		var edits []edit
		for _, b := range f.Body.(*hclsyntax.Body).Blocks {
			if b.Type != "module" || len(b.Labels) != 1 {
				continue
			}
			for _, c := range cs {
				if c.Module != b.Labels[0] {
					continue
				}
				a := b.Body.Attributes[c.Attr]
				comment := " # was " + c.Why
				if a == nil {
					// No version argument yet: add it after source.
					s := b.Body.Attributes["source"]
					if s == nil {
						return fmt.Errorf("%s: module %q has no source", file, c.Module)
					}
					end := s.SrcRange.End.Byte
					edits = append(edits, edit{end, end, "\n  " + c.Attr + " = " + hclString(c.To), comment})
					continue
				}
				r := a.Expr.Range()
				edits = append(edits, edit{r.Start.Byte, r.End.Byte, hclString(c.To), comment})
			}
		}
		sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
		out := string(src)
		for _, e := range edits {
			rest := out[e.end:]
			lineEnd := strings.IndexByte(rest, '\n')
			if lineEnd < 0 {
				lineEnd = len(rest)
			}
			comment := ""
			if strings.TrimSpace(rest[:lineEnd]) == "" {
				comment = e.comment
			}
			out = out[:e.start] + e.text + comment + rest
		}
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// LockGaps finds lock files of root modules with providers whose
// checksums cover fewer platforms than wanted: no zh checksums (from the
// registry's signed list, which covers every platform) and fewer h1
// checksums than platforms. That happens when providers came from a cache
// or mirror, and terraform init on another platform then fails its
// checksum check.
func LockGaps(ws *Workspace, platforms int) []LockGap {
	var out []LockGap
	for _, m := range ws.Modules {
		if !m.Root {
			continue
		}
		path := filepath.Join(m.Dir, ".terraform.lock.hcl")
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		f, diags := hclsyntax.ParseConfig(src, path, hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		var short []string
		for _, b := range f.Body.(*hclsyntax.Body).Blocks {
			if b.Type != "provider" || len(b.Labels) != 1 {
				continue
			}
			h1, zh := 0, 0
			if a := b.Body.Attributes["hashes"]; a != nil {
				if v, d := a.Expr.Value(nil); !d.HasErrors() && v.CanIterateElements() {
					for it := v.ElementIterator(); it.Next(); {
						_, e := it.Element()
						if !e.IsKnown() || e.IsNull() {
							continue
						}
						switch {
						case strings.HasPrefix(e.AsString(), "h1:"):
							h1++
						case strings.HasPrefix(e.AsString(), "zh:"):
							zh++
						}
					}
				}
			}
			if zh == 0 && h1 < platforms {
				short = append(short, strings.TrimPrefix(b.Labels[0], "registry.terraform.io/"))
			}
		}
		if len(short) > 0 {
			sort.Strings(short)
			out = append(out, LockGap{File: filepath.ToSlash(filepath.Join(m.Rel, ".terraform.lock.hcl")), Providers: short})
		}
	}
	return out
}
