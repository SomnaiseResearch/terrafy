package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// PolicyTestTool proves custom Rego rules against fixture modules.
type PolicyTestTool struct{ E *Engine }

func (PolicyTestTool) Name() string { return "tf_policy_test" }
func (PolicyTestTool) Description() string {
	return "Prove the team's own Rego rules (the policy-authoring skill) against fixture modules: compile the .rego files of a " +
		"directory with the built-in pack's helpers (compile errors come with file and line), run them on each case's " +
		"directory, and compare the rule ids they report with the ids the case expects. A case that breaks the rule expects " +
		"its id; one that keeps it expects none. Says whether the quality gate runs the directory already ([policy] dirs or " +
		"~/.terrafy/policies). Only custom rules count; the built-in TFY rules are left out."
}
func (PolicyTestTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"rules":{"type":"string","description":"Directory with the .rego files; default .terrafy/policies"},
"cases":{"type":"array","items":{"type":"object","properties":{
"dir":{"type":"string","description":"Fixture module directory"},
"expect":{"type":"array","items":{"type":"string"},"description":"Rule ids it must report, none for a compliant case"}},
"required":["dir"]}}},
"required":["cases"],"additionalProperties":false}`)
}
func (PolicyTestTool) Kind() tools.Kind { return tools.KindRead }

type policyTestInput struct {
	Rules string `json:"rules"`
	Cases []struct {
		Dir    string   `json:"dir"`
		Expect []string `json:"expect"`
	} `json:"cases"`
}

func (t PolicyTestTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in policyTestInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	rules := in.Rules
	if rules == "" {
		rules = ".terrafy/policies"
	}
	abs, _ := env.Resolve(rules)
	// Custom policies run sandboxed: no network, no runtime access.
	return tools.Action{Tool: "tf_policy_test", Kind: tools.KindRead, Risk: tools.RiskSafe,
		Summary: fmt.Sprintf("Test the rules in %s against %d case(s)", env.Rel(abs), len(in.Cases))}, nil
}

func (t PolicyTestTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in policyTestInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if len(in.Cases) == 0 {
		return tools.Errorf("give at least one case: a fixture directory that breaks the rule, with the ids it expects")
	}
	rules := in.Rules
	if rules == "" {
		rules = ".terrafy/policies"
	}
	rulesDir, _ := env.Resolve(rules)
	eng, err := policy.New(ctx, []string{rulesDir})
	if err != nil {
		return tools.Errorf("%s does not compile: %s", env.Rel(rulesDir), strings.ReplaceAll(err.Error(), env.Root+string(filepath.Separator), ""))
	}
	var b strings.Builder
	failed := 0
	for _, c := range in.Cases {
		dir, _ := env.Resolve(c.Dir)
		inp, err := policy.FromConfig(dir)
		if err != nil {
			return tools.Errorf("%s: %v", env.Rel(dir), err)
		}
		findings, err := eng.Eval(ctx, inp, "cis")
		if err != nil {
			return tools.Errorf("%s: %v", env.Rel(dir), err)
		}
		got := map[string]bool{}
		var lines []string
		for _, f := range findings {
			if strings.HasPrefix(f.ID, "TFY-") {
				continue
			}
			got[f.ID] = true
			lines = append(lines, fmt.Sprintf("  %s %s %s:%d %s (%s)", f.ID, f.Address, f.File, f.Line, f.Title, f.Severity))
		}
		want := map[string]bool{}
		for _, id := range c.Expect {
			want[id] = true
		}
		var missing, extra []string
		for id := range want {
			if !got[id] {
				missing = append(missing, id)
			}
		}
		for id := range got {
			if !want[id] {
				extra = append(extra, id)
			}
		}
		sort.Strings(missing)
		sort.Strings(extra)
		verdict := "PASS"
		var why []string
		if len(missing) > 0 {
			why = append(why, "expected but not reported: "+strings.Join(missing, ", "))
		}
		if len(extra) > 0 {
			why = append(why, "reported but not expected: "+strings.Join(extra, ", "))
		}
		if len(why) > 0 {
			verdict = "FAIL"
			failed++
		}
		fmt.Fprintf(&b, "%s %s", verdict, env.Rel(dir))
		if len(why) > 0 {
			b.WriteString(": " + strings.Join(why, "; "))
		}
		b.WriteString("\n")
		sort.Strings(lines)
		for _, l := range lines {
			b.WriteString(l + "\n")
		}
	}
	active := false
	for _, d := range t.E.PolicyDirs() {
		if filepath.Clean(d) == filepath.Clean(rulesDir) {
			active = true
		}
	}
	if active {
		b.WriteString("The quality gate runs these rules.")
	} else {
		b.WriteString("The quality gate does not run these rules yet: list the directory in [policy] dirs of the project's .terrafy/config.toml " +
			"(the team gets them once they trust the project), or put the files in ~/.terrafy/policies for this user only.")
	}
	summary := fmt.Sprintf("%d of %d case(s) pass", len(in.Cases)-failed, len(in.Cases))
	return &tools.Result{Content: env.Limit(b.String()), Summary: summary}
}
