package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/iamref"
	"github.com/SomnaiseResearch/terrafy/internal/iamsim"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// IAMSimulateTool evaluates IAM policies offline from the code.
type IAMSimulateTool struct{ E *Engine }

func (IAMSimulateTool) Name() string { return "tf_iam_simulate" }
func (IAMSimulateTool) Description() string {
	return "Simulate IAM offline from the code, without AWS: may a role or user of the module do an action on a resource? It " +
		"evaluates the identity policies (inline, attached, through groups), the permissions boundary, resource policies " +
		"(bucket, queue, topic, secret, repository policies, Lambda permissions) and KMS key policies as IAM does, with " +
		"values only apply knows (a key id, a generated name) kept as {{holes}}; a verdict is allowed, conditional, " +
		"explicit-deny, denied or unknown, with the statements that decide it. Give actions (wildcards allowed) and " +
		"resources (addresses such as aws_s3_bucket.data, a part such as aws_s3_bucket.data/uploads/*, or ARNs; default: " +
		"the module's resources of the action's service). Without actions it summarizes what each principal may do, with " +
		"wildcards expanded to their actions and broad grants named. Use it when a policy changes, before handing a role to " +
		"a workload, and when something gets AccessDenied."
}
func (IAMSimulateTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module directory; default the project root"},
"principal":{"type":"string","description":"Address of a role or user (aws_iam_role.worker); default all of the module"},
"actions":{"type":"array","items":{"type":"string"},"description":"Actions to simulate, such as s3:GetObject; none summarizes the permissions"},
"resources":{"type":"array","items":{"type":"string"},"description":"Addresses, address parts or ARNs; * for every resource"}},
"additionalProperties":false}`)
}
func (IAMSimulateTool) Kind() tools.Kind { return tools.KindRead }

type iamSimInput struct {
	Dir       string   `json:"dir"`
	Principal string   `json:"principal"`
	Actions   []string `json:"actions"`
	Resources []string `json:"resources"`
}

func (t IAMSimulateTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in iamSimInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	dir, _ := env.Resolve(in.Dir)
	what := "the IAM permissions"
	if in.Principal != "" {
		what = "the permissions of " + in.Principal
	}
	// The summary reads the public AWS service reference to expand
	// wildcards; nothing of the project leaves the machine.
	return tools.Action{Tool: "tf_iam_simulate", Kind: tools.KindRead, Risk: tools.RiskSafe, Summary: "Simulate " + what + " in " + env.Rel(dir)}, nil
}

func (t IAMSimulateTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in iamSimInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, _, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	m, err := iamsim.Load(dir, env.Root)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	var principals []string
	if in.Principal != "" {
		if _, ok := m.Principals[in.Principal]; !ok {
			return tools.Errorf("%s is not a role or user of %s; it has: %s", in.Principal, env.Rel(dir), strings.Join(sortedKeys(m.Principals), ", "))
		}
		principals = []string{in.Principal}
	} else {
		principals = sortedKeys(m.Principals)
	}
	if len(principals) == 0 {
		return &tools.Result{Content: env.Rel(dir) + " creates no IAM roles or users.", Summary: "no principals"}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Offline simulation of %s (region %s, account %s).\n", env.Rel(dir), knownOr(m.Region), knownOr(m.Account))
	if len(in.Actions) == 0 {
		ref := iamref.New(filepath.Join(t.E.Home, "cache", "iam-reference"))
		for _, p := range principals {
			b.WriteString("\n" + summarize(ctx, m, m.Principals[p], ref))
		}
	} else {
		counts := map[string]int{}
		for _, p := range principals {
			for _, action := range in.Actions {
				refs := in.Resources
				if len(refs) == 0 {
					refs = m.Defaults(action)
				}
				for _, r := range refs {
					d, err := m.Simulate(p, action, r)
					if err != nil {
						return tools.Errorf("%v", err)
					}
					counts[d.Verdict]++
					b.WriteString(formatDecision(m, d))
				}
			}
		}
		var parts []string
		for _, v := range []string{"allowed", "conditional", "unknown", "denied", "explicit-deny"} {
			if counts[v] > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", counts[v], v))
			}
		}
		b.WriteString("\n" + strings.Join(parts, ", ") + ".")
	}
	if len(m.Notes) > 0 {
		b.WriteString("\n\nNot simulated:\n")
		for _, n := range m.Notes {
			b.WriteString("- " + n + "\n")
		}
	}
	return &tools.Result{Content: env.Limit(strings.TrimRight(b.String(), "\n")), Summary: fmt.Sprintf("%d principal(s) simulated", len(principals))}
}

func knownOr(v string) string {
	if iamsim.HasHole(v) {
		return "not known statically"
	}
	return v
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func formatDecision(m *iamsim.Model, d iamsim.Decision) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s %s on %s", strings.ToUpper(d.Verdict), d.Principal, d.Action, m.Name(d.Resource))
	if len(d.By) > 0 {
		b.WriteString(" (" + strings.Join(d.By, "; ") + ")")
	}
	if len(d.Conditions) > 0 {
		b.WriteString(", if " + strings.Join(d.Conditions, ", ") + " hold")
	}
	b.WriteString("\n")
	for _, n := range d.Notes {
		b.WriteString("  " + m.Name(n) + "\n")
	}
	return b.String()
}

// summarize describes what a principal may do.
func summarize(ctx context.Context, m *iamsim.Model, p *iamsim.Principal, ref *iamref.Ref) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s %s)\n", p.Address, p.Kind, p.ARN)
	if p.Kind == "role" {
		var who []string
		for _, s := range p.Trust {
			if strings.EqualFold(s.Effect, "Allow") {
				who = append(who, s.Principals...)
			}
		}
		if len(who) > 0 {
			b.WriteString("  assumed by: " + strings.Join(dedupeStrings(who), ", ") + "\n")
		}
	}
	section := func(title string, list []iamsim.Statement, effect string) {
		var lines []string
		for _, s := range list {
			if !strings.EqualFold(s.Effect, effect) {
				continue
			}
			lines = append(lines, "    "+statementLine(ctx, m, s, ref))
		}
		if len(lines) > 0 {
			b.WriteString("  " + title + ":\n" + strings.Join(lines, "\n") + "\n")
		}
	}
	section("allows", p.Identity, "Allow")
	section("denies", p.Identity, "Deny")
	if p.HasBoundary {
		if p.BoundaryUnknown {
			b.WriteString("  permissions boundary: not known statically\n")
		} else {
			section("permissions boundary allows at most", p.Boundary, "Allow")
		}
	}
	if broad := broadGrants(p); len(broad) > 0 {
		b.WriteString("  broad grants:\n")
		for _, g := range broad {
			b.WriteString("    " + g + "\n")
		}
	}
	for _, u := range p.Unknown {
		b.WriteString("  not known offline: " + u + "\n")
	}
	return b.String()
}

func statementLine(ctx context.Context, m *iamsim.Model, s iamsim.Statement, ref *iamref.Ref) string {
	actions := strings.Join(s.Actions, ", ")
	if len(s.NotActions) > 0 {
		actions = "everything except " + strings.Join(s.NotActions, ", ")
	}
	var res []string
	for _, r := range s.Resources {
		res = append(res, m.Name(r))
	}
	resources := strings.Join(res, ", ")
	if len(s.NotResources) > 0 {
		resources = "everything except " + strings.Join(s.NotResources, ", ")
	}
	line := actions + " on " + resources
	if len(s.Conditions) > 0 {
		line += " if " + strings.Join(s.Conditions, ", ")
	}
	line += " [" + s.Source + "]"
	for _, a := range s.Actions {
		if strings.ContainsAny(a, "*?") && a != "*" {
			if x := expand(ctx, ref, a); x != "" {
				line += "\n      " + a + ": " + x
			}
		}
	}
	return line
}

// expand describes the actions a wildcard covers, by access level, with
// the permissions management ones named.
func expand(ctx context.Context, ref *iamref.Ref, pattern string) string {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	acts, err := ref.Expand(cctx, pattern)
	if err != nil || len(acts) == 0 {
		return ""
	}
	levels := map[string]int{}
	var perms []string
	for _, a := range acts {
		levels[a.Access]++
		if a.Access == "Permissions management" {
			perms = append(perms, a.Name)
		}
	}
	var parts []string
	for _, l := range []string{"Read", "List", "Write", "Tagging", "Permissions management"} {
		if levels[l] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", levels[l], l))
		}
	}
	out := fmt.Sprintf("%d actions (%s)", len(acts), strings.Join(parts, ", "))
	if len(perms) > 0 {
		if len(perms) > 6 {
			perms = append(perms[:6], "...")
		}
		out += "; permissions management: " + strings.Join(perms, ", ")
	}
	return out
}

// broadGrants names allows that reach far: every action, every action of
// a service on every resource, or passing any role.
func broadGrants(p *iamsim.Principal) []string {
	var out []string
	for _, s := range p.Identity {
		if !strings.EqualFold(s.Effect, "Allow") || len(s.Conditions) > 0 {
			continue
		}
		every := false
		for _, r := range s.Resources {
			if r == "*" {
				every = true
			}
		}
		if len(s.NotActions) > 0 && every {
			out = append(out, "everything except "+strings.Join(s.NotActions, ", ")+" on every resource ["+s.Source+"]")
			continue
		}
		for _, a := range s.Actions {
			if iamsim.BoundaryBlocks(p, a) {
				continue
			}
			switch {
			case a == "*" && every:
				out = append(out, "every action on every resource ["+s.Source+"]")
			case strings.HasSuffix(a, ":*") && every:
				out = append(out, "every "+strings.TrimSuffix(a, ":*")+" action on every resource ["+s.Source+"]")
			case strings.EqualFold(a, "iam:PassRole") && every:
				out = append(out, "iam:PassRole on every role, so it can hand any role to a service ["+s.Source+"]")
			}
		}
	}
	return out
}

func dedupeStrings(list []string) []string {
	sort.Strings(list)
	var out []string
	for i, s := range list {
		if i == 0 || s != list[i-1] {
			out = append(out, s)
		}
	}
	return out
}
