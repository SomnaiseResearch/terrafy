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
		"state or cloud (a virtual plan): the module as it was before (base: a git revision, default HEAD, the last commit; or turn, " +
		"the files as they were when this turn began, which needs no git) is applied with mocked providers into a test state, and the " +
		"working tree is planned against it. Terraform follows the moved and removed blocks, " +
		"so the result lists moves, creates, destroys, updates with each changed argument (policy documents by statement, references " +
		"that switch objects), objects removed blocks let go, data sources read with other arguments and changed outputs. Use it to " +
		"prove that a refactor changes nothing (only moves) and to check what a change does before you finish. It cannot tell which " +
		"updates replace an object (providers are mocked). Needs git and Terraform 1.11 or later."
}
func (DiffTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Root module directory; default the working directory"},
"base":{"type":"string","description":"What to compare with: a git revision (its merge base with HEAD), or turn for the files as they were when this turn began; default HEAD in a git repository, turn elsewhere"},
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
		base = "turn"
		if _, _, err := gitrev.MergeBase(ctx, dir, "HEAD"); err == nil {
			base = "HEAD"
		}
	}
	baseRoot, err := os.MkdirTemp("", "terrafy-base-")
	if err != nil {
		return tools.Errorf("%v", err)
	}
	defer os.RemoveAll(baseRoot)
	var headRoot, rel, against string
	if base == "turn" {
		// The project as it was when this turn began: a copy with the
		// files the turn changed put back.
		headRoot = t.E.Root
		if rel, err = filepath.Rel(t.E.Root, dir); err != nil || strings.HasPrefix(rel, "..") {
			return tools.Errorf("%s is outside the project", env.Rel(dir))
		}
		originals := map[string]*string{}
		if env.Checkpoints != nil {
			originals = env.Checkpoints.Originals()
		}
		if len(originals) == 0 {
			return &tools.Result{Content: "Nothing changed in this turn yet, so the virtual plan would show no changes. Compare with a git revision (base) instead.", Summary: "no changes this turn"}
		}
		if err := copyProject(t.E.Root, baseRoot); err != nil {
			return tools.Errorf("copying the project: %v", err)
		}
		for path, orig := range originals {
			r, err := filepath.Rel(t.E.Root, path)
			if err != nil || strings.HasPrefix(r, "..") {
				continue
			}
			target := filepath.Join(baseRoot, r)
			if orig == nil {
				_ = os.Remove(target)
				continue
			}
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			if err := os.WriteFile(target, []byte(*orig), 0o644); err != nil {
				return tools.Errorf("%v", err)
			}
		}
		against = "the start of this turn (the files changed with the file tools)"
	} else {
		top, mergeBase, err := gitrev.MergeBase(ctx, dir, base)
		if err != nil {
			return tools.Errorf("%v (base turn compares with the start of this turn without git)", err)
		}
		real := dir
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			real = r
		}
		if rel, err = filepath.Rel(top, real); err != nil || strings.HasPrefix(rel, "..") {
			return tools.Errorf("%s is outside the git repository", env.Rel(dir))
		}
		if err := gitrev.Extract(ctx, top, mergeBase, baseRoot); err != nil {
			return tools.Errorf("reading %s: %v", base, err)
		}
		headRoot = top
		against = fmt.Sprintf("%s (%.7s)", base, mergeBase)
	}
	vp, err := t.E.Runner.VirtualPlan(ctx, terraform.VirtualPlanOptions{HeadRoot: headRoot, BaseRoot: baseRoot, Module: rel, VarFiles: in.VarFiles, OnOutput: progressFn(env)})
	if err != nil {
		return tools.Errorf("%v", err)
	}
	head := fmt.Sprintf("Virtual plan of %s: the working tree against %s, providers mocked.\n\n", env.Rel(dir), against)
	summary := vp.Counts()
	switch {
	case vp.Plan == nil:
		summary = "could not plan"
	case !vp.Changes():
		summary = "no infrastructure changes; " + summary
	}
	return &tools.Result{Content: head + vp.Render(), Summary: summary, IsError: vp.Plan == nil}
}
