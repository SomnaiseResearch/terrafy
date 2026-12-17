package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// PlanCompareTool compares two plans object by object.
type PlanCompareTool struct{ E *Engine }

func (PlanCompareTool) Name() string { return "tf_plan_compare" }
func (PlanCompareTool) Description() string {
	return "Compare two plans object by object: which objects change differently (another action, another reason for a " +
		"replacement, other planned values; secrets masked). By default a module's latest plan against its previous one in " +
		"this session; with another module, the two modules' latest plans (envs/stage against envs/prod: a change that only " +
		"updates the database in stage may replace it in prod); with a .json file, a plan from terraform show -json, such as " +
		"one from CI. Plan the modules with tf_plan first. tf_plan already says what changed since the module's previous plan."
}
func (PlanCompareTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module whose latest plan is compared; default the project root"},
"with":{"type":"string","description":"Another module directory, or a plan JSON file; default the module's previous plan"}},
"additionalProperties":false}`)
}
func (PlanCompareTool) Kind() tools.Kind { return tools.KindRead }

type planCompareInput struct {
	Dir  string `json:"dir"`
	With string `json:"with"`
}

func (t PlanCompareTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in planCompareInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	dir, _ := env.Resolve(in.Dir)
	a := tools.Action{Tool: "tf_plan_compare", Kind: tools.KindRead, Risk: tools.RiskSafe, Summary: "Compare the plans of " + env.Rel(dir)}
	if in.With != "" {
		abs, inside := env.Resolve(in.With)
		a.Summary += " with " + env.Rel(abs)
		if strings.HasSuffix(in.With, ".json") {
			a.Paths = []string{abs}
			if !inside {
				// A plan file outside the project: ask, as for reading it.
				a.Outside = []string{abs}
				a.Risk = tools.RiskNormal
			}
		}
	}
	return a, nil
}

func (t PlanCompareTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in planCompareInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, _ := env.Resolve(in.Dir)
	cur, prev := t.E.LastPlan(dir), t.E.PreviousPlan(dir)
	if cur == nil {
		// Without credentials tf_plan plans offline against the local
		// state; offline plans are compared with offline plans.
		cur, prev = t.E.OfflinePlans(dir)
	}
	if cur == nil || cur.Plan == nil {
		return tools.Errorf("%s has no plan in this session: run tf_plan first", env.Rel(dir))
	}
	var first, second *tfjson.Plan
	var firstName, secondName string
	switch {
	case in.With == "":
		if prev == nil || prev.Plan == nil {
			return tools.Errorf("%s was planned once in this session: there is no previous plan to compare with", env.Rel(dir))
		}
		first, second, firstName, secondName = prev.Plan, cur.Plan, "the previous plan", "the latest"
	case strings.HasSuffix(in.With, ".json"):
		abs, _ := env.Resolve(in.With)
		data, err := os.ReadFile(abs)
		if err != nil {
			return tools.Errorf("%v", err)
		}
		var p tfjson.Plan
		if err := json.Unmarshal(data, &p); err != nil {
			return tools.Errorf("%s is not a plan in JSON (terraform show -json): %v", env.Rel(abs), err)
		}
		first, second, firstName, secondName = cur.Plan, &p, env.Rel(dir), env.Rel(abs)
	default:
		other, _ := env.Resolve(in.With)
		op := t.E.LastPlan(other)
		if op == nil {
			op, _ = t.E.OfflinePlans(other)
		}
		if op == nil || op.Plan == nil {
			return tools.Errorf("%s has no plan in this session: run tf_plan on it first", env.Rel(other))
		}
		first, second, firstName, secondName = cur.Plan, op.Plan, env.Rel(dir), env.Rel(other)
	}
	deltas := terraform.ComparePlans(first, second)
	if len(deltas) == 0 {
		return &tools.Result{Content: fmt.Sprintf("The plans of %s and %s change the same objects the same way.", firstName, secondName), Summary: "same changes"}
	}
	text := fmt.Sprintf("Objects that change differently in %s and %s:\n", firstName, secondName) + terraform.FormatPlanDeltas(deltas, firstName, secondName, 60)
	return &tools.Result{Content: env.Limit(strings.TrimRight(text, "\n")), Summary: fmt.Sprintf("%d object(s) differ", len(deltas))}
}
