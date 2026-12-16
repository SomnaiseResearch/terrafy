package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// RehearseTool rehearses a change to a deployed AWS root module in the
// local sandbox.
type RehearseTool struct{ E *Engine }

func (RehearseTool) Name() string { return "sandbox_rehearse" }
func (RehearseTool) Description() string {
	return "Rehearse a change to an AWS root module in the local sandbox: the module as it was (at the start of this turn, at a git " +
		"revision, or by default at HEAD in a git repository) is deployed in the emulator, the change is applied on top, planned " +
		"again and everything is destroyed. It shows what only applying a change to existing infrastructure shows: forced " +
		"replacements, failures at apply time, perpetual diffs. Never touches a real account. Takes minutes and needs Docker; use it " +
		"for risky changes to modules that are deployed, or when the user wants to be sure a change applies cleanly."
}
func (RehearseTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Root module; default the project root"},
"base":{"type":"string","description":"turn (the start of this turn), or a git revision such as origin/main; default HEAD in a git repository, else turn"}},
"additionalProperties":false}`)
}
func (RehearseTool) Kind() tools.Kind { return tools.KindExecute }
func (t RehearseTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in rehearseInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	abs, _ := env.Resolve(in.Dir)
	return tools.Action{Tool: "sandbox_rehearse", Kind: tools.KindExecute, Risk: tools.RiskNormal,
		Summary: "Rehearse the change to " + env.Rel(abs) + " in the sandbox", Target: env.Rel(abs), RuleHint: "sandbox_rehearse",
		Reasons: []string{"applies and destroys in the local emulator in Docker, never in a real account; real credentials are removed"}}, nil
}

type rehearseInput struct {
	Dir  string `json:"dir"`
	Base string `json:"base"`
}

func (t RehearseTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in rehearseInput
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
	baseRoot, err := os.MkdirTemp("", "terrafy-rehearse-base-")
	if err != nil {
		return tools.Errorf("%v", err)
	}
	defer os.RemoveAll(baseRoot)
	headRoot, rel, against, stop := t.E.baseVersion(ctx, env, dir, in.Base, baseRoot)
	if stop != nil {
		return stop
	}
	// The base copy keeps directories that the turn created; only
	// Terraform files there make a version to deploy.
	if files, _ := filepath.Glob(filepath.Join(baseRoot, rel, "*.tf")); len(files) == 0 {
		return tools.Errorf("%s did not exist at %s, so there is no deployed version to rehearse on; sandbox_apply tests a new module", env.Rel(dir), against)
	}
	moduleDir := filepath.Join(headRoot, rel)
	res, err := t.E.Rehearse(ctx, headRoot, moduleDir, baseRoot, "", progressFn(env))
	if err != nil {
		return tools.Errorf("%v", err)
	}
	head := fmt.Sprintf("Rehearsal of %s in the sandbox: %s deployed first, then the change applied on top.\n\n", env.Rel(dir), against)
	summary := "rehearsed"
	switch {
	case !res.BaseApplied:
		summary = "the base version did not deploy"
	case res.Risky():
		summary = "risky: see replacements or failures"
	}
	return &tools.Result{Content: env.Limit(head + res.Summary()), Summary: summary, IsError: !res.BaseApplied}
}
