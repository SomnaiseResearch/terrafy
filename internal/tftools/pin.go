package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// PinTool pins the module sources of root modules: git refs to commits,
// registry ranges to exact versions.
type PinTool struct{ E *Engine }

func (PinTool) Name() string { return "tf_pin" }
func (PinTool) Description() string {
	return "Pin what root modules depend on, so the next init cannot pull other code: git module sources on a tag or branch get the " +
		"commit (git ls-remote; annotated tags resolve to their commit), registry modules with a version range get the exact version " +
		"init installed or the newest match, each with a comment that says what it followed. Child modules keep their ranges. Also " +
		"lists lock files with checksums for one platform only. check=true only reports. Use it after adding module calls to a root " +
		"module, and when the gate notes a module that follows a git tag."
}
func (PinTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Directory to pin below; default the project root"},
"check":{"type":"boolean","description":"Only report what is not pinned"}},"additionalProperties":false}`)
}
func (PinTool) Kind() tools.Kind { return tools.KindEdit }
func (t PinTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Dir   string `json:"dir"`
		Check bool   `json:"check"`
	}
	_ = json.Unmarshal(input, &in)
	abs, _ := env.Resolve(in.Dir)
	a := tools.Action{Tool: "tf_pin", Kind: tools.KindEdit, Risk: tools.RiskNormal, Summary: "Pin module sources below " + env.Rel(abs),
		Target: env.Rel(abs), RuleHint: "tf_pin", Paths: []string{abs},
		Reasons: []string{"asks git remotes and the Terraform registry which commit or version each source follows (read-only)"}}
	if in.Check {
		a.Kind = tools.KindNetwork
		a.Summary = "Check module pins below " + env.Rel(abs)
	}
	return a, nil
}

func (t PinTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir   string `json:"dir"`
		Check bool   `json:"check"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, inside := env.Resolve(in.Dir)
	if !inside {
		return tools.Errorf("%s is outside the project", env.Rel(dir))
	}
	ws, err := terraform.Scan(dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	plan := terraform.PlanPins(ctx, ws, t.E.Registry, terraform.LsRemote)
	plan.Locks = terraform.LockGaps(ws, 4)
	var b strings.Builder
	for _, c := range plan.Changes {
		verb := "pinned"
		if in.Check {
			verb = "not pinned"
		}
		fmt.Fprintf(&b, "%s:%d module %q followed %s: %s, %s = %q\n", c.File, c.Line, c.Module, c.Why, verb, c.Attr, c.To)
	}
	for _, s := range plan.Skipped {
		fmt.Fprintf(&b, "cannot pin %s\n", s)
	}
	for _, l := range plan.Locks {
		fmt.Fprintf(&b, "%s has checksums for one platform only (%s): run terraform providers lock -platform=linux_amd64 -platform=linux_arm64 -platform=darwin_amd64 -platform=darwin_arm64 there\n",
			l.File, strings.Join(l.Providers, ", "))
	}
	if len(plan.Changes) == 0 && len(plan.Skipped) == 0 && len(plan.Locks) == 0 {
		return &tools.Result{Content: fmt.Sprintf("Everything is pinned: %d module source(s) follow a commit or an exact version.", plan.Pinned), Summary: "all pinned"}
	}
	if in.Check || len(plan.Changes) == 0 {
		return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("%d to pin", len(plan.Changes))}
	}
	var changed []string
	for _, c := range plan.Changes {
		path := filepath.Join(ws.Root, filepath.FromSlash(c.File))
		if env.Checkpoints != nil {
			env.Checkpoints.Snapshot(path)
		}
		changed = append(changed, path)
	}
	if err := terraform.ApplyPins(ws.Root, plan.Changes); err != nil {
		return tools.Errorf("%v", err)
	}
	t.E.Invalidate()
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("pinned %d module source(s)", len(plan.Changes)), Changed: dedupe(changed)}
}

func dedupe(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
