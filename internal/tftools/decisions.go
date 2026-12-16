package tftools

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// decisionDirs are where projects keep architecture decision records.
var decisionDirs = []string{"docs/adr", "docs/adrs", "docs/decisions", "docs/architecture/decisions", "doc/adr", "doc/decisions", "adr", "adrs", "decisions", "architecture/decisions"}

// decisionRecords lists a project's architecture decision records as
// "title (path)", at most max of them, the newest (highest numbered) last.
func decisionRecords(root string, max int) []string {
	var out []string
	for _, d := range decisionDirs {
		entries, err := os.ReadDir(filepath.Join(root, d))
		if err != nil {
			continue
		}
		var names []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md") && !strings.EqualFold(e.Name(), "README.md") && !strings.EqualFold(e.Name(), "index.md") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, n := range names {
			rel := filepath.ToSlash(filepath.Join(d, n))
			out = append(out, decisionTitle(filepath.Join(root, d, n), n)+" ("+rel+")")
		}
	}
	if len(out) > max {
		out = append([]string{"... and earlier records"}, out[len(out)-max:]...)
	}
	return out
}

// decisionTitle is a record's first heading, else its file name.
func decisionTitle(path, name string) string {
	f, err := os.Open(path)
	if err != nil {
		return strings.TrimSuffix(name, filepath.Ext(name))
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for i := 0; sc.Scan() && i < 20; i++ {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "# ") {
			title := strings.TrimSpace(strings.TrimPrefix(line, "# "))
			if len(title) > 120 {
				title = title[:120] + "..."
			}
			return title
		}
	}
	return strings.TrimSuffix(name, filepath.Ext(name))
}
