package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// PlanExplainTool debugs the last plan of a module.
type PlanExplainTool struct{ E *Engine }

func (PlanExplainTool) Name() string { return "tf_plan_explain" }
func (PlanExplainTool) Description() string {
	return "Debug the last tf_plan of a module. With address: the exact before and after of every attribute that changes " +
		"(secrets masked), which change forces a replacement, which values are known only after apply and why (the object " +
		"they come from is created, replaced or read at apply), changes that are only formatting or order (JSON key order, " +
		"a reordered list: the usual perpetual diff), and what the object reads and what reads it. With expression: its value " +
		"in the plan, as terraform console would show it, or why it is unknown (for an \"Unknown condition value\" or a count " +
		"that depends on apply). Without either: the replacements with their reasons and the formatting-only updates."
}
func (PlanExplainTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module whose last plan to read; default the project root"},
"address":{"type":"string","description":"An object of the plan, e.g. aws_lambda_function.api or module.net.aws_subnet.private[0]"},
"expression":{"type":"string","description":"An expression to evaluate with the plan's values, e.g. aws_lambda_function.api.arn or length(aws_subnet.private)"}},
"additionalProperties":false}`)
}
func (PlanExplainTool) Kind() tools.Kind   { return tools.KindRead }
func (PlanExplainTool) ParallelSafe() bool { return true }
func (PlanExplainTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	return tools.Action{Tool: "tf_plan_explain", Kind: tools.KindRead, Risk: tools.RiskSafe, Summary: "Explain the last plan"}, nil
}

func (t PlanExplainTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir        string `json:"dir"`
		Address    string `json:"address"`
		Expression string `json:"expression"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, _, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	last := t.E.ViewPlan(dir)
	if last == nil || last.Plan == nil {
		return tools.Errorf("there is no plan of %s in this session: run tf_plan first", env.Rel(dir))
	}
	p := last.Plan
	var b strings.Builder
	switch {
	case in.Address != "":
		e, err := terraform.ExplainResource(p, in.Address)
		if err != nil {
			return tools.Errorf("%v", err)
		}
		fmt.Fprintf(&b, "%s: %s\n", e.Address, e.Action)
		for _, d := range e.Diffs {
			mark := ""
			if d.Forces {
				mark += " [forces replacement]"
			}
			if d.Formatting {
				mark += " [formatting or order only]"
			}
			switch {
			case d.Unknown:
				fmt.Fprintf(&b, "  %s: %s -> (known after apply)%s\n", d.Path, orNull(d.Before), mark)
			default:
				fmt.Fprintf(&b, "  %s: %s -> %s%s\n", d.Path, orNull(d.Before), orNull(d.After), mark)
			}
		}
		if len(e.UnknownBecause) > 0 {
			b.WriteString("Known only after apply, because:\n")
			var attrs []string
			for a := range e.UnknownBecause {
				attrs = append(attrs, a)
			}
			sort.Strings(attrs)
			for _, a := range attrs {
				fmt.Fprintf(&b, "  %s: %s\n", a, strings.Join(e.UnknownBecause[a], "; "))
			}
		}
		if len(e.Reads) > 0 {
			fmt.Fprintf(&b, "Reads: %s\n", strings.Join(e.Reads, ", "))
		}
		if len(e.ReadBy) > 0 {
			fmt.Fprintf(&b, "Read by: %s\n", strings.Join(e.ReadBy, ", "))
		}
		formatting := 0
		for _, d := range e.Diffs {
			if d.Formatting {
				formatting++
			}
		}
		if formatting > 0 && formatting == len(e.Diffs) {
			b.WriteString("Every change is formatting or order only: the provider normalizes the value differently from the code. Write it the way the provider returns it (jsonencode with the same key order, a set instead of a list), or ignore_changes when another system writes it.\n")
		}
	case in.Expression != "":
		v, notes, err := terraform.EvalInPlan(p, in.Expression)
		if err != nil {
			fmt.Fprintf(&b, "%s does not evaluate: %v\n", in.Expression, err)
		} else {
			fmt.Fprintf(&b, "%s = %s\n", in.Expression, v)
		}
		if len(notes) > 0 {
			b.WriteString("Unknown at plan time:\n")
			for _, n := range notes {
				fmt.Fprintf(&b, "  %s\n", n)
			}
			b.WriteString("A condition, count or for_each needs values known at plan time: depend on what the configuration sets (a name, a variable) rather than on what the provider sets at apply, or split the change into two applies.\n")
		}
	default:
		a := last.Analysis
		if a != nil {
			for _, c := range a.Changes {
				if c.Action != "replace" {
					continue
				}
				why := "an argument that cannot change in place"
				if len(c.ReplacePaths) > 0 {
					why = strings.Join(c.ReplacePaths, ", ")
				}
				fmt.Fprintf(&b, "replace %s because of %s\n", c.Address, why)
			}
		}
		if fo := terraform.FormattingOnly(p); len(fo) > 0 {
			b.WriteString("Updates that change only formatting or order (perpetual diff candidates):\n")
			for _, f := range fo {
				fmt.Fprintf(&b, "  %s\n", f)
			}
		}
		if b.Len() == 0 {
			b.WriteString("No replacement and no formatting-only update in the last plan. Name an address for its full diff, or an expression to evaluate.")
		}
	}
	return &tools.Result{Content: env.Limit(strings.TrimSpace(b.String())), Summary: "plan explained"}
}

func orNull(s string) string {
	if s == "" {
		return "null"
	}
	return s
}
