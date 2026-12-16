// Package upgrade reports what moving a module to another provider version
// breaks. The module is checked against the schema of the version it uses
// and against the schema of the target version; the problems only the
// target has are the work list of the upgrade.
package upgrade

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	goversion "github.com/hashicorp/go-version"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

var (
	majorRE = regexp.MustCompile(`^\d+$`)
	minorRE = regexp.MustCompile(`^\d+\.\d+$`)
	exactRE = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
)

// Constraint turns what a person types after --to into a version
// constraint: nothing or latest for the newest version, 6 for the newest
// 6.x, 6.2 for the newest 6.2.x, 6.2.1 for exactly that, and a constraint
// with an operator as it is.
func Constraint(to string) (string, error) {
	to = strings.TrimSpace(to)
	switch {
	case to == "" || strings.EqualFold(to, "latest"):
		return "", nil
	case majorRE.MatchString(to):
		var major int
		fmt.Sscanf(to, "%d", &major)
		return fmt.Sprintf(">= %d.0.0, < %d.0.0", major, major+1), nil
	case minorRE.MatchString(to):
		return "~> " + to + ".0", nil
	case exactRE.MatchString(to):
		return "= " + to, nil
	}
	if _, err := goversion.NewConstraint(to); err != nil {
		return "", fmt.Errorf("%q is not a version: use latest, 6, 6.2, 6.2.1 or a constraint such as \"~> 6.0\"", to)
	}
	return to, nil
}

// Change is one problem the target version has with the module that the
// current version does not have.
type Change struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Address string `json:"address,omitempty"`
	// Breaks is true for errors: validate and plan fail on the target
	// until the code changes. Otherwise it is a deprecation.
	Breaks  bool   `json:"breaks"`
	Message string `json:"message"`
}

// Report is the work list of one provider upgrade in one module.
type Report struct {
	Module   string `json:"module"`
	Provider string `json:"provider"`
	From     string `json:"from"`
	To       string `json:"to"`
	// Guide is the provider's own upgrade guide for the target major
	// version, when the registry has one.
	Guide string `json:"guide,omitempty"`
	// Note says why the report could not compare two versions.
	Note    string   `json:"note,omitempty"`
	Changes []Change `json:"changes"`
	// Existing are deprecations the module has already, which the target
	// still accepts: the time to replace them is while upgrading.
	Existing []Change `json:"existing,omitempty"`
	// Changelog is what the provider's changelog says between the
	// versions about the types the module uses.
	Changelog *Changelog `json:"changelog,omitempty"`
}

// Breaking counts the changes that make validate fail.
func (r *Report) Breaking() int {
	n := 0
	for _, c := range r.Changes {
		if c.Breaks {
			n++
		}
	}
	return n
}

// MajorChange reports whether the upgrade crosses a major version.
func (r *Report) MajorChange() bool {
	from, err1 := goversion.NewVersion(r.From)
	to, err2 := goversion.NewVersion(r.To)
	return err1 == nil && err2 == nil && to.Segments()[0] > from.Segments()[0]
}

// Text is the report for a person or the agent.
func (r *Report) Text() string {
	var b strings.Builder
	name := strings.TrimPrefix(r.Provider, "registry.terraform.io/")
	from := r.From
	if from == "" {
		from = "an unknown version"
	}
	fmt.Fprintf(&b, "Upgrading %s from %s to %s in %s: ", name, from, r.To, r.Module)
	breaks := r.Breaking()
	switch {
	case len(r.Changes) == 0:
		b.WriteString("the code needs no change for the schema.\n")
	default:
		fmt.Fprintf(&b, "%d to change, %d deprecated.\n", breaks, len(r.Changes)-breaks)
	}
	for _, c := range r.Changes {
		mark := "deprecated"
		if c.Breaks {
			mark = "breaks"
		}
		where := fmt.Sprintf("%s:%d", c.File, c.Line)
		if c.Address != "" {
			where += " " + c.Address
		}
		fmt.Fprintf(&b, "  %s: %s: %s\n", mark, where, c.Message)
	}
	if len(r.Existing) > 0 {
		fmt.Fprintf(&b, "Deprecated already, and still accepted by %s: replace them while upgrading:\n", r.To)
		for _, c := range r.Existing {
			where := fmt.Sprintf("%s:%d", c.File, c.Line)
			if c.Address != "" {
				where += " " + c.Address
			}
			fmt.Fprintf(&b, "  deprecated: %s: %s\n", where, c.Message)
		}
	}
	if r.Note != "" {
		b.WriteString(r.Note + "\n")
	}
	if r.Guide != "" {
		fmt.Fprintf(&b, "Upgrade guide: %s\n", r.Guide)
	}
	if r.MajorChange() {
		b.WriteString("A new major version can also change behavior the schema does not show (defaults, computed values): read the guide and review the plan.\n")
	}
	return b.String()
}

// Compare checks every file of m against the current schemas and against
// the same schemas with target in place of its provider, and keeps what
// only the target reports. read returns a file's source.
func Compare(m *terraform.Module, read func(string) ([]byte, error), current map[string]terraform.Loaded, target terraform.Loaded) (*Report, error) {
	r := &Report{Module: m.Rel, Provider: target.Address, To: target.Version}
	next := map[string]terraform.Loaded{}
	for addr, l := range current {
		if strings.EqualFold(addr, target.Address) {
			r.From = l.Version
			continue
		}
		next[addr] = l
	}
	next[target.Address] = target
	key := func(i terraform.Issue) string {
		msg := i.Message
		for _, v := range []string{r.From, r.To} {
			if v != "" {
				msg = strings.ReplaceAll(msg, v, "{version}")
			}
		}
		return fmt.Sprintf("%s|%d|%s|%s|%s", i.File, i.Line, i.Severity, i.Address, msg)
	}
	files := append([]string(nil), m.Files...)
	sort.Strings(files)
	for _, f := range files {
		if !strings.HasSuffix(f, ".tf") {
			continue
		}
		src, err := read(filepath.Join(m.Dir, f))
		if err != nil {
			return nil, err
		}
		before := map[string]bool{}
		if r.From != "" {
			for _, i := range terraform.CheckFile(f, src, m, current) {
				before[key(i)] = true
			}
		}
		for _, i := range terraform.CheckFile(f, src, m, next) {
			if before[key(i)] && i.Severity != "error" && i.Address != "" {
				r.Existing = append(r.Existing, Change{File: f, Line: i.Line, Address: i.Address, Message: i.Message})
				continue
			}
			if before[key(i)] || i.Address == "" {
				// Not new with the target, or a syntax problem the
				// upgrade does not cause.
				continue
			}
			msg := strings.ReplaceAll(i.Message, "; check tf_docs for its replacement", "; the upgrade guide or the docs name its replacement")
			r.Changes = append(r.Changes, Change{File: f, Line: i.Line, Address: i.Address, Breaks: i.Severity == "error", Message: msg})
		}
	}
	sort.SliceStable(r.Changes, func(a, b int) bool {
		if r.Changes[a].Breaks != r.Changes[b].Breaks {
			return r.Changes[a].Breaks
		}
		return false
	})
	return r, nil
}

// GuideSlug picks the provider's upgrade guide for a major version from the
// guide page slugs of the registry (version-6-upgrade, 4.0-upgrade-guide,
// version_6_upgrade, ...).
func GuideSlug(slugs []string, major int) string {
	num := regexp.MustCompile(`\d+`)
	for _, s := range slugs {
		if !strings.Contains(strings.ToLower(s), "upgrade") {
			continue
		}
		if n := num.FindString(s); n == fmt.Sprint(major) {
			return s
		}
	}
	return ""
}
