package upgrade

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	goversion "github.com/hashicorp/go-version"
)

// Entry is one line of a provider's changelog.
type Entry struct {
	Version string `json:"version"`
	Section string `json:"section"` // breaking, notes, features, enhancements, bug fixes
	Text    string `json:"text"`
	// Types are the project's resource and data source types it names.
	Types []string `json:"types,omitempty"`
}

// Changelog is what a provider's changelog says between two versions,
// for one project.
type Changelog struct {
	// Breaking are the breaking changes, all of them: one the project's
	// types do not name can still concern it (a provider argument).
	Breaking []Entry `json:"breaking,omitempty"`
	// Behavior are notes, bug fixes and enhancements that name a type the
	// project uses: what changes for it without a schema change.
	Behavior []Entry `json:"behavior,omitempty"`
	// Versions counts the releases read.
	Versions int `json:"versions"`
}

var (
	releaseRE   = regexp.MustCompile(`^##\s+v?(\d+\.\d+\.\d+)\b`)
	sectionRE   = regexp.MustCompile(`^([A-Z][A-Z ]+):\s*$`)
	entryRE     = regexp.MustCompile(`^\s*[*-]\s+(.+)$`)
	issueLinkRE = regexp.MustCompile(`\s*\(\[(?:GH-|#)\d+\]\([^)]*\)(?:,\s*\[(?:GH-|#)\d+\]\([^)]*\))*\)`)
	typeWordRE  = regexp.MustCompile(`[a-z][a-z0-9]*_[a-z0-9_]+`)
)

// ParseChangelog reads a provider's CHANGELOG.md (## X.Y.Z sections with
// NOTES:, BREAKING CHANGES:, FEATURES:, ENHANCEMENTS: and BUG FIXES:) for
// the releases after from up to to, and keeps the breaking changes and
// the entries that name one of types.
func ParseChangelog(text, from, to string, types map[string]bool) Changelog {
	var c Changelog
	lo, err1 := goversion.NewVersion(from)
	hi, err2 := goversion.NewVersion(to)
	if err1 != nil || err2 != nil {
		return c
	}
	cur, section := "", ""
	for _, line := range strings.Split(text, "\n") {
		if m := releaseRE.FindStringSubmatch(line); m != nil {
			cur, section = "", ""
			if v, err := goversion.NewVersion(m[1]); err == nil && v.GreaterThan(lo) && !v.GreaterThan(hi) {
				cur = m[1]
				c.Versions++
			}
			continue
		}
		if cur == "" {
			continue
		}
		if m := sectionRE.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			section = strings.ToLower(strings.TrimSpace(m[1]))
			if section == "breaking changes" {
				section = "breaking"
			}
			continue
		}
		m := entryRE.FindStringSubmatch(line)
		if m == nil || section == "" {
			continue
		}
		e := Entry{Version: cur, Section: section, Text: clean(m[1])}
		seen := map[string]bool{}
		for _, w := range typeWordRE.FindAllString(m[1], -1) {
			if types[w] && !seen[w] {
				seen[w] = true
				e.Types = append(e.Types, w)
			}
		}
		sort.Strings(e.Types)
		switch {
		case section == "breaking":
			c.Breaking = append(c.Breaking, e)
		case len(e.Types) > 0 && (section == "notes" || section == "bug fixes" || section == "enhancements"):
			c.Behavior = append(c.Behavior, e)
		}
	}
	return c
}

// clean removes the issue links and markdown emphasis of an entry.
func clean(s string) string {
	s = issueLinkRE.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

// Text renders what the changelog says, with at most max lines per kind.
func (c Changelog) Text(max int) string {
	if c.Versions == 0 {
		return ""
	}
	var b strings.Builder
	write := func(title string, list []Entry) {
		if len(list) == 0 {
			return
		}
		b.WriteString(title + "\n")
		for i, e := range list {
			if i == max {
				fmt.Fprintf(&b, "  ... and %d more\n", len(list)-max)
				break
			}
			fmt.Fprintf(&b, "  %s (%s): %s\n", e.Version, e.Section, e.Text)
		}
	}
	fmt.Fprintf(&b, "Changelog, %d release(s):\n", c.Versions)
	write("Breaking changes:", c.Breaking)
	write("Changes to the types in use (notes, bug fixes, enhancements):", c.Behavior)
	if len(c.Breaking)+len(c.Behavior) == 0 {
		b.WriteString("  nothing that names the types in use\n")
	}
	return b.String()
}
