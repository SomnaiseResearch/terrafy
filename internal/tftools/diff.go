package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/gitrev"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// DiffTool shows what a change does to every object of a root module with
// a virtual plan: no credentials, no state, any provider.
type DiffTool struct{ E *Engine }

func (DiffTool) Name() string { return "tf_diff" }
func (DiffTool) Description() string {
	return "See what the change in the working tree does to every object of a root module, for any provider, without credentials, " +
		"state or cloud (a virtual plan): the module as a git revision has it (base, default HEAD: the last commit) is applied with " +
		"mocked providers into a test state, and the working tree is planned against it. Terraform follows the moved and removed blocks, " +
		"so the result lists moves, creates, destroys, updates with each changed argument (policy documents by statement, references " +
		"that switch objects), objects removed blocks let go, data sources read with other arguments and changed outputs. Use it to " +
		"prove that a refactor changes nothing (only moves) and to check what a change does before you finish. It cannot tell which " +
		"updates replace an object (providers are mocked). Needs git and Terraform 1.11 or later."
}
func (DiffTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Root module directory; default the working directory"},
"base":{"type":"string","description":"Git revision to compare with (its merge base with HEAD); default HEAD, the last commit"},
"var_files":{"type":"array","items":{"type":"string"},"description":"Variable files for both versions, relative to the module, after terraform.tfvars and *.auto.tfvars"}},"additionalProperties":false}`)
}
func (DiffTool) Kind() tools.Kind { return tools.KindExecute }
func (t DiffTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Dir string `json:"dir"`
	}
	_ = json.Unmarshal(input, &in)
	abs, _ := env.Resolve(in.Dir)
	a := tools.Action{Tool: "tf_diff", Kind: tools.KindExecute, Risk: tools.RiskNormal, Summary: "Virtual plan of " + env.Rel(abs), Target: env.Rel(abs), RuleHint: "tf_diff"}
	execRisk(&a, abs, "plan")
	return a, nil
}

func (t DiffTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir      string   `json:"dir"`
		Base     string   `json:"base"`
		VarFiles []string `json:"var_files"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	dir, _, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	base := in.Base
	if base == "" {
		base = "HEAD"
	}
	top, mergeBase, err := gitrev.MergeBase(ctx, dir, base)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	real := dir
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		real = r
	}
	rel, err := filepath.Rel(top, real)
	if err != nil || strings.HasPrefix(rel, "..") {
		return tools.Errorf("%s is outside the git repository", env.Rel(dir))
	}
	baseRoot, err := os.MkdirTemp("", "terrafy-base-")
	if err != nil {
		return tools.Errorf("%v", err)
	}
	defer os.RemoveAll(baseRoot)
	if err := gitrev.Extract(ctx, top, mergeBase, baseRoot); err != nil {
		return tools.Errorf("reading %s: %v", base, err)
	}
	vp, err := t.E.Runner.VirtualPlan(ctx, terraform.VirtualPlanOptions{HeadRoot: top, BaseRoot: baseRoot, Module: rel, VarFiles: in.VarFiles, OnOutput: progressFn(env)})
	if err != nil {
		return tools.Errorf("%v", err)
	}
	head := fmt.Sprintf("Virtual plan of %s: the working tree against %s (%.7s), providers mocked.\n\n", env.Rel(dir), base, mergeBase)
	summary := vp.Counts()
	switch {
	case vp.Plan == nil:
		summary = "could not plan"
	case !vp.Changes():
		summary = "no infrastructure changes; " + summary
	}
	return &tools.Result{Content: head + vp.Render(), Summary: summary, IsError: vp.Plan == nil}
}
