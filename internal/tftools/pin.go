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
		"completes lock files that hold checksums for one platform only (terraform providers lock for linux and darwin, amd64 and arm64), " +
		"so CI on another platform does not fail. check=true only reports. Use it after adding module calls to a root " +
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
	plan.Locks, plan.LockErrors = terraform.LockGaps(ws, 4)
	var b strings.Builder
	for _, c := range plan.Changes {
		verb := "pinned"
		if in.Check {
			verb = "not pinned"
		}
		fmt.Fprintf(&b, "%s:%d module %q followed %s: %s, %s = %q\n", c.File, c.Line, c.Module, c.Why, verb, c.Attr, c.To)
		if c.Note != "" {
			fmt.Fprintf(&b, "  %s\n", c.Note)
		}
	}
	for _, s := range plan.Skipped {
		fmt.Fprintf(&b, "cannot pin %s\n", s)
	}
	lockArgs := []string{"providers", "lock", "-platform=linux_amd64", "-platform=linux_arm64", "-platform=darwin_amd64", "-platform=darwin_arm64"}
	if in.Check || t.E.Runner.Bin == nil {
		for _, l := range plan.Locks {
			fmt.Fprintf(&b, "%s has checksums for one platform only (%s): terraform %s there adds the others\n", l.File, strings.Join(l.Providers, ", "), strings.Join(lockArgs, " "))
		}
	}
	for _, l := range plan.LockErrors {
		fmt.Fprintf(&b, "%s cannot be checked, and terraform init rejects it too: %s\n", l.File, strings.Join(l.Problems, "; "))
	}
	if len(plan.Changes) == 0 && len(plan.Skipped) == 0 && len(plan.Locks) == 0 && len(plan.LockErrors) == 0 {
		return &tools.Result{Content: fmt.Sprintf("Everything is pinned: %d module source(s) follow a commit or an exact version.", plan.Pinned), Summary: "all pinned"}
	}
	if in.Check {
		return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("%d to pin", len(plan.Changes)+len(plan.Locks))}
	}
	var changed []string
	for _, c := range plan.Changes {
		path := filepath.Join(ws.Root, filepath.FromSlash(c.File))
		if env.Checkpoints != nil {
			env.Checkpoints.Snapshot(path)
		}
		changed = append(changed, path)
	}
	if len(plan.Changes) > 0 {
		if err := terraform.ApplyPins(ws.Root, plan.Changes); err != nil {
			return tools.Errorf("%v", err)
		}
	}
	// Lock files with checksums of one platform make CI on another fail:
	// add the checksums of the four common ones.
	fixedLocks := 0
	if t.E.Runner.Bin != nil {
		for _, l := range plan.Locks {
			path := filepath.Join(ws.Root, filepath.FromSlash(l.File))
			if env.Checkpoints != nil {
				env.Checkpoints.Snapshot(path)
			}
			out, err := t.E.Runner.Run(ctx, filepath.Dir(path), lockArgs, terraform.RunOptions{OnOutput: progressFn(env)})
			if err != nil || out == nil || out.ExitCode != 0 {
				msg := "failed"
				if out != nil {
					msg = tail(tools.StripANSI(out.Combined()), 400)
				} else if err != nil {
					msg = err.Error()
				}
				fmt.Fprintf(&b, "%s: adding the checksums of the other platforms failed: %s\n", l.File, strings.TrimSpace(msg))
				continue
			}
			fixedLocks++
			changed = append(changed, path)
			fmt.Fprintf(&b, "%s: added the checksums of linux_amd64, linux_arm64, darwin_amd64 and darwin_arm64 for %s\n", l.File, strings.Join(l.Providers, ", "))
		}
	}
	t.E.Invalidate()
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("pinned %d module source(s), %d lock file(s) completed", len(plan.Changes), fixedLocks), Changed: dedupe(changed)}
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
