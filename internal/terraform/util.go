package terraform

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/agext/levenshtein"
)

// compareVersions compares dotted versions numerically (1.10.0 > 1.9.3).
// Pre-release suffixes sort before the release.
func compareVersions(a, b string) int {
	split := func(v string) ([]int, string) {
		v = strings.TrimPrefix(v, "v")
		pre := ""
		if i := strings.IndexAny(v, "-+"); i >= 0 {
			pre = v[i:]
			v = v[:i]
		}
		var nums []int
		for _, p := range strings.Split(v, ".") {
			n, _ := strconv.Atoi(p)
			nums = append(nums, n)
		}
		return nums, pre
	}
	an, ap := split(a)
	bn, bp := split(b)
	for i := 0; i < max(len(an), len(bn)); i++ {
		var x, y int
		if i < len(an) {
			x = an[i]
		}
		if i < len(bn) {
			y = bn[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case ap == bp:
		return 0
	case ap == "":
		return 1
	case bp == "":
		return -1
	}
	return strings.Compare(ap, bp)
}

// Suggest returns up to n candidates closest to name, for "did you mean".
func Suggest(name string, candidates []string, n int) []string {
	type scored struct {
		s string
		d int
	}
	var list []scored
	limit := max(3, len(name)/3)
	for _, c := range candidates {
		d := levenshtein.Distance(name, c, nil)
		// Shared stems catch renamed arguments, e.g. https_only vs https_traffic_only_enabled.
		if strings.Contains(c, name) || strings.Contains(name, c) {
			d = min(d, 2)
		}
		if d <= limit {
			list = append(list, scored{c, d})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].d != list[j].d {
			return list[i].d < list[j].d
		}
		return list[i].s < list[j].s
	})
	var out []string
	for i := 0; i < len(list) && i < n; i++ {
		out = append(out, list[i].s)
	}
	return out
}

// plural writes a count with its noun: 1 resource, 2 resources.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
