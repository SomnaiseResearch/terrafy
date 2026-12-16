package tftools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// EvalTool evaluates expressions in a module's context, offline.
type EvalTool struct{ E *Engine }

func (EvalTool) Name() string { return "tf_eval" }
func (EvalTool) Description() string {
	return "Evaluate Terraform expressions in the context of a module, offline: locals, variables, functions, for expressions, " +
		"conditionals, cidrsubnet layouts, the keys a for_each gets. Each expression is planned in a copy of the project with every " +
		"provider mocked: what depends on variables, locals, data sources (mocked values) and functions comes back as its value; " +
		"what needs the attributes of a resource is known only after apply. Pass vars to try values for variables (others that " +
		"need one get placeholders). Use it to see what a complex expression produces before or after you write it, instead of " +
		"working it out in your head."
}
func (EvalTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module directory; default the project root"},
"expressions":{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":20,"description":"Terraform expressions, e.g. local.subnets or { for s in var.subnets : s.name => s }"},
"vars":{"type":"object","description":"Values for variables as JSON, e.g. {\"azs\": [\"eu-central-1a\", \"eu-central-1b\"]}"}},
"required":["expressions"],"additionalProperties":false}`)
}
func (EvalTool) Kind() tools.Kind { return tools.KindExecute }
func (t EvalTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in evalInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	abs, _ := env.Resolve(in.Dir)
	return tools.Action{Tool: "tf_eval", Kind: tools.KindExecute, Risk: tools.RiskNormal,
		Summary: fmt.Sprintf("Evaluate %d expression(s) in %s", len(in.Expressions), env.Rel(abs)), Target: env.Rel(abs), RuleHint: "tf_eval",
		Reasons: []string{"plans a copy of the project with mocked providers; nothing in the project changes and no cloud is called"}}, nil
}

type evalInput struct {
	Dir         string         `json:"dir"`
	Expressions []string       `json:"expressions"`
	Vars        map[string]any `json:"vars"`
}

func (t EvalTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in evalInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if len(in.Expressions) == 0 {
		return tools.Errorf("give at least one expression")
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	dir, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	results, err := terraform.Evaluate(ctx, t.E.Runner, t.E.Root, dir, m, in.Expressions, terraform.HCLValues(in.Vars))
	if err != nil {
		return tools.Errorf("%v", err)
	}
	var b strings.Builder
	failed := 0
	for _, r := range results {
		switch {
		case r.Error != "":
			failed++
			fmt.Fprintf(&b, "%s\n  error: %s\n", r.Expr, r.Error)
		case r.Unknown == "all":
			fmt.Fprintf(&b, "%s\n  (known after apply: it depends on what a resource returns)\n", r.Expr)
		default:
			note := ""
			if r.Unknown == "part" {
				note = "  (parts known after apply show as null)\n"
			}
			fmt.Fprintf(&b, "%s =\n%s\n%s", r.Expr, indentJSON(r.Value), note)
		}
	}
	return &tools.Result{Content: env.Limit(strings.TrimRight(b.String(), "\n")),
		Summary: fmt.Sprintf("%d evaluated, %d failed", len(results)-failed, failed)}
}

// indentJSON prints a value compactly when it is short, else indented.
func indentJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "  null"
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) == nil && compact.Len() <= 120 {
		return "  " + compact.String()
	}
	var out bytes.Buffer
	if json.Indent(&out, raw, "  ", "  ") != nil {
		return "  " + string(raw)
	}
	return "  " + out.String()
}
