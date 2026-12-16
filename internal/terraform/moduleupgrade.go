package terraform

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	hcversion "github.com/hashicorp/go-version"
)

// ModuleUpgrade is what moving a registry module call to another version
// does to the code that calls it.
type ModuleUpgrade struct {
	Call     string        `json:"call"`
	File     string        `json:"file"`
	Line     int           `json:"line"`
	Source   string        `json:"source"`
	From     string        `json:"from"`
	To       string        `json:"to"`
	Breaking []UpgradeItem `json:"breaking,omitempty"`
	// Changes do not break the code but change what it does or offers:
	// defaults the call relies on, new inputs and outputs.
	Changes   []UpgradeItem `json:"changes,omitempty"`
	Providers []string      `json:"providers,omitempty"`
	Changelog string        `json:"changelog,omitempty"`
	Compare   string        `json:"compare,omitempty"`
}

// UpgradeItem is one difference between the versions.
type UpgradeItem struct {
	Kind   string `json:"kind"` // input, output, default, type, provider
	Name   string `json:"name"`
	Detail string `json:"detail"`
	Where  string `json:"where,omitempty"`
}

// ModuleOutdated is a registry module call with its versions.
type ModuleOutdated struct {
	Module     string `json:"module"` // directory of the calling module
	Call       string `json:"call"`
	Source     string `json:"source"`
	Constraint string `json:"constraint"`
	Current    string `json:"current"`
	Newest     string `json:"newest"`
	Majors     int    `json:"majors_behind"`
}

// registrySource splits "ns/name/provider" (with an optional registry
// host) or reports that the source is not a registry module.
func registrySource(src string) (ns, name, provider string, ok bool) {
	src = strings.TrimPrefix(src, "registry.terraform.io/")
	parts := strings.Split(src, "/")
	if len(parts) != 3 || strings.Contains(src, "::") || strings.HasPrefix(src, ".") {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// newestMatchingVersion is the newest version that a constraint allows,
// or the newest of all when the constraint is empty.
func newestMatchingVersion(versions []string, constraint string) string {
	var cs hcversion.Constraints
	if constraint != "" {
		c, err := hcversion.NewConstraint(constraint)
		if err != nil {
			return ""
		}
		cs = c
	}
	var best *hcversion.Version
	for _, s := range versions {
		v, err := hcversion.NewVersion(s)
		if err != nil || v.Prerelease() != "" {
			continue
		}
		if cs != nil && !cs.Check(v) {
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

// installedModuleVersion reads the version init installed for a call.
func installedModuleVersion(dir, call string) string {
	data, err := os.ReadFile(filepath.Join(dir, ".terraform", "modules", "modules.json"))
	if err != nil {
		return ""
	}
	re := regexp.MustCompile(`"Key":\s*"` + regexp.QuoteMeta(call) + `",\s*"Source":\s*"[^"]*",\s*"Version":\s*"([^"]+)"`)
	if m := re.FindSubmatch(data); m != nil {
		return string(m[1])
	}
	return ""
}

// OutdatedModules lists the registry module calls of a workspace with the
// version in use (installed, else the newest the constraint allows) and
// the newest release.
func OutdatedModules(ctx context.Context, reg *Registry, ws *Workspace) []ModuleOutdated {
	var out []ModuleOutdated
	for _, m := range ws.Modules {
		for _, c := range m.ModuleCalls {
			ns, name, prov, ok := registrySource(c.Source)
			if !ok {
				continue
			}
			versions, err := reg.ModuleVersions(ctx, ns, name, prov)
			if err != nil || len(versions) == 0 {
				continue
			}
			cur := installedModuleVersion(m.Dir, c.Name)
			if cur == "" {
				cur = newestMatchingVersion(versions, c.Version)
			}
			newest := newestMatchingVersion(versions, "")
			o := ModuleOutdated{Module: m.Rel, Call: c.Name, Source: c.Source, Constraint: c.Version, Current: cur, Newest: newest}
			if a, err1 := hcversion.NewVersion(cur); err1 == nil {
				if b, err2 := hcversion.NewVersion(newest); err2 == nil {
					o.Majors = b.Segments()[0] - a.Segments()[0]
				}
			}
			out = append(out, o)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Majors > out[j].Majors })
	return out
}

// PlanModuleUpgrade compares the interface of a call's module in the
// version in use with the target version (the newest when to is empty)
// and names, with their places, what the calling code must change.
// fetch reads a URL (for the changelog); nil skips the changelog.
func PlanModuleUpgrade(ctx context.Context, reg *Registry, m *Module, call ModuleCall, to string, fetch func(context.Context, string) ([]byte, error)) (*ModuleUpgrade, error) {
	ns, name, prov, ok := registrySource(call.Source)
	if !ok {
		return nil, fmt.Errorf("module %q comes from %s, not from a registry: compare its git tags instead", call.Name, call.Source)
	}
	versions, err := reg.ModuleVersions(ctx, ns, name, prov)
	if err != nil {
		return nil, err
	}
	from := installedModuleVersion(m.Dir, call.Name)
	if from == "" {
		from = newestMatchingVersion(versions, call.Version)
	}
	if to == "" {
		to = newestMatchingVersion(versions, "")
	}
	if from == "" || to == "" {
		return nil, fmt.Errorf("no published version of %s matches %q", call.Source, call.Version)
	}
	old, err := reg.Module(ctx, ns, name, prov, from)
	if err != nil {
		return nil, fmt.Errorf("reading %s %s: %w", call.Source, from, err)
	}
	next, err := reg.Module(ctx, ns, name, prov, to)
	if err != nil {
		return nil, fmt.Errorf("reading %s %s: %w", call.Source, to, err)
	}
	up := &ModuleUpgrade{Call: call.Name, File: call.File, Line: call.Line, Source: call.Source, From: from, To: to}
	passed := map[string]bool{}
	for _, a := range call.Args {
		passed[a] = true
	}
	where := fmt.Sprintf("%s:%d", call.File, call.Line)
	oldIn := map[string]ModuleInput{}
	for _, in := range old.Inputs {
		oldIn[in.Name] = in
	}
	newIn := map[string]ModuleInput{}
	for _, in := range next.Inputs {
		newIn[in.Name] = in
	}
	for _, in := range old.Inputs {
		n, kept := newIn[in.Name]
		switch {
		case !kept && passed[in.Name]:
			up.Breaking = append(up.Breaking, UpgradeItem{"input", in.Name, "removed in " + to + ", and the call sets it", where})
		case !kept:
		case passed[in.Name] && n.Type != in.Type && n.Type != "" && in.Type != "":
			up.Breaking = append(up.Breaking, UpgradeItem{"type", in.Name, "type changes from " + in.Type + " to " + n.Type, where})
		case !passed[in.Name] && n.Default != in.Default && !n.Required:
			up.Changes = append(up.Changes, UpgradeItem{"default", in.Name, "default changes from " + brief(in.Default) + " to " + brief(n.Default) + "; the call relies on it: set " + in.Name + " = " + brief(in.Default) + " to keep the old behavior", where})
		}
	}
	for _, in := range next.Inputs {
		if _, had := oldIn[in.Name]; had {
			continue
		}
		if in.Required && !passed[in.Name] {
			up.Breaking = append(up.Breaking, UpgradeItem{"input", in.Name, "new and required (" + in.Type + "): the call must set it", where})
		} else {
			up.Changes = append(up.Changes, UpgradeItem{"input", in.Name, "new (" + firstSentence(in.Description) + ")", ""})
		}
	}
	newOut := map[string]bool{}
	for _, o := range next.Outputs {
		newOut[o.Name] = true
	}
	refs := outputRefs(m, call.Name)
	for _, o := range old.Outputs {
		if newOut[o.Name] {
			continue
		}
		if at, used := refs[o.Name]; used {
			up.Breaking = append(up.Breaking, UpgradeItem{"output", o.Name, "removed in " + to + ", and the code reads module." + call.Name + "." + o.Name, strings.Join(at, ", ")})
		}
	}
	oldProv := map[string]string{}
	for _, p := range old.Provider {
		src, c, _ := strings.Cut(p, " ")
		oldProv[src] = c
	}
	for _, p := range next.Provider {
		src, c, _ := strings.Cut(p, " ")
		if oldProv[src] == c {
			continue
		}
		line := src + ": " + orNone(oldProv[src]) + " → " + orNone(c)
		if v := m.Locked[FullAddress(src)]; v != "" && c != "" {
			if cs, err := hcversion.NewConstraint(c); err == nil {
				if lv, err := hcversion.NewVersion(v); err == nil && !cs.Check(lv) {
					up.Breaking = append(up.Breaking, UpgradeItem{"provider", src, "needs " + c + ", the lock file has " + v + ": upgrade the provider first (tf_upgrade)", "the lock file of " + orNone(m.Rel)})
				}
			}
		}
		up.Providers = append(up.Providers, line)
	}
	if repo := strings.TrimSuffix(next.Source, ".git"); strings.HasPrefix(repo, "https://github.com/") {
		up.Compare = repo + "/compare/v" + from + "...v" + to
		if fetch != nil {
			up.Changelog = changelogBetween(ctx, fetch, repo, from, to)
		}
	}
	return up, nil
}

// outputRefs finds module.<call>.<output> in the calling module, by
// output, with file and line.
func outputRefs(m *Module, call string) map[string][]string {
	re := regexp.MustCompile(`module\.` + regexp.QuoteMeta(call) + `\.([A-Za-z0-9_-]+)`)
	out := map[string][]string{}
	for _, f := range m.Files {
		data, err := os.ReadFile(filepath.Join(m.Dir, f))
		if err != nil {
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, mm := range re.FindAllStringSubmatch(line, -1) {
				out[mm[1]] = append(out[mm[1]], fmt.Sprintf("%s:%d", f, i+1))
			}
		}
	}
	return out
}

var changelogHeadRE = regexp.MustCompile(`^#{1,3}\s*\[?v?(\d+\.\d+\.\d+)\]?`)

// changelogBetween takes the sections of the module's CHANGELOG.md for
// the versions after from up to to, and keeps what they mark as
// breaking, with the version it came with.
func changelogBetween(ctx context.Context, fetch func(context.Context, string) ([]byte, error), repo, from, to string) string {
	raw := strings.Replace(repo, "https://github.com/", "https://raw.githubusercontent.com/", 1)
	var data []byte
	for _, ref := range []string{"v" + to, to} {
		if b, err := fetch(ctx, raw+"/"+ref+"/CHANGELOG.md"); err == nil && len(b) > 0 {
			data = b
			break
		}
	}
	if data == nil {
		return ""
	}
	lo, err1 := hcversion.NewVersion(from)
	hi, err2 := hcversion.NewVersion(to)
	if err1 != nil || err2 != nil {
		return ""
	}
	var out []string
	cur := ""
	inBreaking := false
	for _, line := range strings.Split(string(data), "\n") {
		if m := changelogHeadRE.FindStringSubmatch(line); m != nil {
			v, err := hcversion.NewVersion(m[1])
			cur = ""
			if err == nil && v.GreaterThan(lo) && !v.GreaterThan(hi) {
				cur = m[1]
			}
			inBreaking = false
			continue
		}
		if cur == "" {
			continue
		}
		t := strings.TrimSpace(line)
		upper := strings.ToUpper(t)
		if strings.HasPrefix(t, "#") {
			inBreaking = strings.Contains(upper, "BREAKING")
			continue
		}
		if (inBreaking || strings.Contains(upper, "BREAKING")) && strings.HasPrefix(t, "*") || (inBreaking || strings.Contains(upper, "BREAKING")) && strings.HasPrefix(t, "-") {
			out = append(out, cur+": "+strings.TrimSpace(strings.TrimLeft(t, "*- ")))
		}
		if len(out) >= 40 {
			out = append(out, "...")
			break
		}
	}
	return strings.Join(out, "\n")
}

func brief(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "(none)"
	}
	if len(s) > 60 {
		return s[:60] + "..."
	}
	return s
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, ". "); i > 0 {
		s = s[:i]
	}
	return brief(s)
}
