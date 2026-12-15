package eval

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LoadRound reads the results of a round directory, preferring the latest
// rescored file: results.deploy.jsonl, results.rescored.jsonl, results.jsonl.
func LoadRound(dir string) ([]Result, string, error) {
	for _, name := range []string{"results.deploy.jsonl", "results.rescored.jsonl", "results.jsonl"} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			rs, err := ReadJSONL(p)
			return rs, name, err
		}
	}
	return nil, "", fmt.Errorf("%s holds no results", dir)
}

// Compare renders a Markdown comparison of two sets of results, per
// variant: pass rate over all runs, and the averages on the tasks both
// sets ran (runs that failed for infrastructure reasons are left out).
func Compare(nameA string, a []Result, nameB string, b []Result) string {
	// Two rounds of one variant each (Terrafy in one, the baseline in the
	// other) are compared with each other.
	if va, vb := onlyVariant(a), onlyVariant(b); va != "" && vb != "" && va != vb {
		a = relabel(a, va+" vs "+vb)
		b = relabel(b, va+" vs "+vb)
	}
	type key struct{ task, variant string }
	group := func(rs []Result) map[key][]Result {
		m := map[key][]Result{}
		for _, r := range rs {
			m[key{r.Task, r.Variant}] = append(m[key{r.Task, r.Variant}], r)
		}
		return m
	}
	ga, gb := group(a), group(b)
	variants := map[string]bool{}
	for k := range ga {
		variants[k.variant] = true
	}
	for k := range gb {
		variants[k.variant] = true
	}
	var vs []string
	for v := range variants {
		vs = append(vs, v)
	}
	sort.Strings(vs)
	var out strings.Builder
	fmt.Fprintf(&out, "| | %s | %s |\n|---|---|---|\n", nameA, nameB)
	for _, v := range vs {
		pass := func(rs []Result) string {
			n, p := 0, 0
			for _, r := range rs {
				if r.Variant != v || r.AgentError != "" {
					continue
				}
				n++
				if r.Checks.Pass {
					p++
				}
			}
			if n == 0 {
				return "n/a"
			}
			return fmt.Sprintf("%d/%d", p, n)
		}
		fmt.Fprintf(&out, "| %s: all checks | %s | %s |\n", v, pass(a), pass(b))
		var sa, sb struct{ tools, reqs, secs float64 }
		shared := 0
		for k, ra := range ga {
			rb, ok := gb[k]
			if k.variant != v || !ok {
				continue
			}
			ma, okA := mean(ra)
			mb, okB := mean(rb)
			if !okA || !okB {
				continue
			}
			shared++
			sa.tools, sa.reqs, sa.secs = sa.tools+ma[0], sa.reqs+ma[1], sa.secs+ma[2]
			sb.tools, sb.reqs, sb.secs = sb.tools+mb[0], sb.reqs+mb[1], sb.secs+mb[2]
		}
		if shared == 0 {
			continue
		}
		n := float64(shared)
		fmt.Fprintf(&out, "| %s: tool calls (%d shared tasks) | %.1f | %.1f |\n", v, shared, sa.tools/n, sb.tools/n)
		fmt.Fprintf(&out, "| %s: model requests | %.1f | %.1f |\n", v, sa.reqs/n, sb.reqs/n)
		fmt.Fprintf(&out, "| %s: seconds | %.0f | %.0f |\n", v, sa.secs/n, sb.secs/n)
	}
	return out.String()
}

// mean averages tool calls, requests and seconds over runs without an
// infrastructure failure.
func mean(rs []Result) ([3]float64, bool) {
	var m [3]float64
	n := 0
	for _, r := range rs {
		if r.AgentError != "" {
			continue
		}
		n++
		m[0] += float64(r.ToolCalls)
		m[1] += float64(r.Requests)
		m[2] += r.Seconds
	}
	if n == 0 {
		return m, false
	}
	for i := range m {
		m[i] /= float64(n)
	}
	return m, true
}

// onlyVariant returns the variant of results that all share one, else "".
func onlyVariant(rs []Result) string {
	v := ""
	for _, r := range rs {
		if v != "" && r.Variant != v {
			return ""
		}
		v = r.Variant
	}
	return v
}

func relabel(rs []Result, variant string) []Result {
	out := make([]Result, len(rs))
	for i, r := range rs {
		r.Variant = variant
		out[i] = r
	}
	return out
}
