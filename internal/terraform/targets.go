package terraform

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Targeting is what a plan with exclusions or glob targets runs on.
type Targeting struct {
	// Targets are the -target flags for the plan.
	Targets []string `json:"targets"`
	// Excluded are the resources the exclude patterns name.
	Excluded []string `json:"excluded,omitempty"`
	// Dependents are left out too: they depend on an excluded resource,
	// and a target would pull that resource back in.
	Dependents []string `json:"dependents,omitempty"`
	// Total counts the resources of the configuration and the state.
	Total int `json:"total"`
}

// Summary says in a line or two what the plan leaves out.
func (t *Targeting) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Planned %d of %d resources with -target.", len(t.Targets), t.Total)
	if len(t.Excluded) > 0 {
		fmt.Fprintf(&b, " Excluded: %s.", joinLimited(t.Excluded, 12))
	}
	if len(t.Dependents) > 0 {
		fmt.Fprintf(&b, " Also left out because they depend on an excluded resource: %s.", joinLimited(t.Dependents, 12))
	}
	return b.String()
}

// NeedsTargeting reports whether targets or excludes need expanding: an
// exclusion, or a target with a glob.
func NeedsTargeting(targets, excludes []string) bool {
	if len(excludes) > 0 {
		return true
	}
	for _, t := range targets {
		if strings.ContainsAny(stripKeys(t), "*?") {
			return true
		}
	}
	return false
}

var instanceKeys = regexp.MustCompile(`\[[^\]]*\]`)

// stripKeys turns an instance address into its resource address.
func stripKeys(addr string) string { return instanceKeys.ReplaceAllString(addr, "") }

// ExpandTargets turns target patterns (globs allowed) and exclude patterns
// into -target flags for the module in dir, which must be initialized.
// Terraform's own dependency graph (terraform graph) gives the resources
// and what depends on what; the state, when it can be listed, adds the
// objects only it has (their configuration was removed, so the plan
// destroys them). Without targets everything is planned but the excluded
// resources and the resources that depend on them, since a target pulls
// in what it depends on.
func (r *Runner) ExpandTargets(ctx context.Context, dir string, targets, excludes []string, env []string) (*Targeting, error) {
	out, err := r.Run(ctx, dir, []string{"graph", "-no-color"}, RunOptions{Env: env})
	if err != nil {
		return nil, err
	}
	if out.ExitCode != 0 {
		return nil, fmt.Errorf("terraform graph: %s", firstErrorLine(out.Combined()))
	}
	nodes, edges := parseGraph(out.Stdout)
	var stateOnly []string
	if st, err := r.Run(ctx, dir, []string{"state", "list"}, RunOptions{Env: env}); err == nil && st.ExitCode == 0 {
		inConfig := map[string]bool{}
		for _, n := range nodes {
			inConfig[n] = true
		}
		for _, line := range strings.Split(st.Stdout, "\n") {
			addr := strings.TrimSpace(line)
			if addr == "" || strings.HasPrefix(addr, "data.") || strings.Contains(addr, ".data.") {
				continue
			}
			if !inConfig[stripKeys(addr)] {
				stateOnly = append(stateOnly, addr)
			}
		}
	}
	return expandTargets(nodes, edges, stateOnly, targets, excludes)
}

// expandTargets is ExpandTargets on a parsed graph. edges[a] lists what a
// depends on.
func expandTargets(nodes []string, edges map[string][]string, stateOnly, targets, excludes []string) (*Targeting, error) {
	for _, e := range excludes {
		if strings.Contains(e, "[") {
			return nil, fmt.Errorf("exclude %q names an instance; exclusions name resources or modules (aws_instance.web, module.app, module.*.aws_s3_bucket.logs)", e)
		}
	}
	res := &Targeting{}
	for _, n := range nodes {
		if !isDataAddress(n) {
			res.Total++
		}
	}
	res.Total += len(stateOnly)
	universe := append(append([]string{}, nodes...), stateOnly...)
	excluded := map[string]bool{}
	for _, pat := range excludes {
		n := 0
		for _, a := range universe {
			if MatchAddress(pat, stripKeys(a)) {
				excluded[a] = true
				n++
			}
		}
		if n == 0 {
			return nil, fmt.Errorf("exclude %q matches no resource of the configuration or the state", pat)
		}
	}
	// What depends on an excluded resource, directly or through others.
	dependents := map[string][]string{}
	for a, deps := range edges {
		for _, d := range deps {
			dependents[d] = append(dependents[d], a)
		}
	}
	left := map[string]bool{}
	queue := make([]string, 0, len(excluded))
	for a := range excluded {
		queue = append(queue, a)
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, d := range dependents[cur] {
			if !excluded[d] && !left[d] {
				left[d] = true
				queue = append(queue, d)
			}
		}
	}
	keep := func(a string) bool {
		c := stripKeys(a)
		return !excluded[a] && !excluded[c] && !left[a] && !left[c]
	}
	seen := map[string]bool{}
	add := func(a string) {
		if isDataAddress(a) {
			// Data sources are read when what needs them is planned.
			return
		}
		if !seen[a] && keep(a) {
			seen[a] = true
			res.Targets = append(res.Targets, a)
		}
	}
	if len(targets) == 0 {
		for _, a := range universe {
			add(a)
		}
	}
	for _, pat := range targets {
		if !strings.ContainsAny(stripKeys(pat), "*?") {
			// A plain address or instance goes through as written.
			add(pat)
			continue
		}
		n := 0
		for _, a := range universe {
			if MatchAddress(pat, stripKeys(a)) {
				add(a)
				n++
			}
		}
		if n == 0 {
			return nil, fmt.Errorf("target %q matches no resource of the configuration or the state", pat)
		}
	}
	for a := range excluded {
		res.Excluded = append(res.Excluded, a)
	}
	for a := range left {
		res.Dependents = append(res.Dependents, a)
	}
	sort.Strings(res.Targets)
	sort.Strings(res.Excluded)
	sort.Strings(res.Dependents)
	if len(res.Targets) == 0 {
		return nil, fmt.Errorf("nothing is left to plan: the exclusions and what depends on them cover every resource")
	}
	return res, nil
}

func isDataAddress(a string) bool {
	return strings.HasPrefix(a, "data.") || strings.Contains(a, ".data.")
}

var (
	graphNodeRE = regexp.MustCompile(`^\s*"([^"]+)" \[label=`)
	graphEdgeRE = regexp.MustCompile(`^\s*"([^"]+)" -> "([^"]+)"`)
)

// parseGraph reads the output of terraform graph (Terraform 1.7 and
// later): the resources, and for each what it depends on.
func parseGraph(dot string) ([]string, map[string][]string) {
	var nodes []string
	seen := map[string]bool{}
	edges := map[string][]string{}
	for _, line := range strings.Split(dot, "\n") {
		if m := graphEdgeRE.FindStringSubmatch(line); m != nil {
			edges[m[1]] = append(edges[m[1]], m[2])
			continue
		}
		if m := graphNodeRE.FindStringSubmatch(line); m != nil && !seen[m[1]] {
			seen[m[1]] = true
			nodes = append(nodes, m[1])
		}
	}
	return nodes, edges
}

// MatchAddress matches a resource address against a pattern, segment by
// segment, with * and ? inside a segment. A pattern that ends in a module
// (module.app) or in * covers everything below it: module.app.*,
// module.*.aws_s3_bucket.logs and aws_instance.* work as expected.
func MatchAddress(pattern, addr string) bool {
	ps := strings.Split(stripKeys(pattern), ".")
	as := strings.Split(addr, ".")
	prefix := ps[len(ps)-1] == "*" || (len(ps) >= 2 && ps[len(ps)-2] == "module")
	if len(as) < len(ps) || (!prefix && len(as) != len(ps)) {
		return false
	}
	for i, p := range ps {
		if ok, err := path.Match(p, as[i]); err != nil || !ok {
			return false
		}
	}
	return true
}
