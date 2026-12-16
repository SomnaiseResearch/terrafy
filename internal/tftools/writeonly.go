package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// WriteOnlyTool moves secrets into write-only arguments.
type WriteOnlyTool struct{ E *Engine }

func (WriteOnlyTool) Name() string { return "tf_write_only" }
func (WriteOnlyTool) Description() string {
	return "Keep secrets out of the plan and the state: rewrite every argument of a module that has a write-only twin in the " +
		"locked provider's schema (password to password_wo, secret_string to secret_string_wo, value to value_wo) with its " +
		"_wo_version set to 1, and mark the variables used only there ephemeral, so the secret never reaches a stored file and " +
		"never needs to be read back. Says what still holds the secret (a random_password result, a variable an output reads). " +
		"Needs Terraform 1.11 or later. write=false (default) shows the change; write=true writes it."
}
func (WriteOnlyTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module directory; default the project root"},
"write":{"type":"boolean","description":"Write the files (default false: show the change)"}},
"additionalProperties":false}`)
}
func (WriteOnlyTool) Kind() tools.Kind { return tools.KindEdit }

type writeOnlyInput struct {
	Dir   string `json:"dir"`
	Write bool   `json:"write"`
}

func (t WriteOnlyTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in writeOnlyInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	dir, _ := env.Resolve(in.Dir)
	if !in.Write {
		return tools.Action{Tool: "tf_write_only", Kind: tools.KindRead, Risk: tools.RiskSafe, Summary: "Show the write-only rewrite of " + env.Rel(dir)}, nil
	}
	return tools.Action{Tool: "tf_write_only", Kind: tools.KindEdit, Risk: tools.RiskNormal, Target: env.Rel(dir), RuleHint: "tf_write_only",
		Summary: "Move the secrets of " + env.Rel(dir) + " into write-only arguments", Paths: []string{dir}}, nil
}

func (t WriteOnlyTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in writeOnlyInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	loaded := t.E.SchemasFor(ctx, m)
	if len(loaded) == 0 {
		return tools.Errorf("the provider schema of %s is not available: run tf_init first", env.Rel(dir))
	}
	c, err := terraform.MoveToWriteOnly(m, loaded)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if len(c.Moved) == 0 {
		return &tools.Result{Content: "No argument of " + env.Rel(dir) + " has a write-only twin in the locked provider versions.", Summary: "nothing to move"}
	}
	var b strings.Builder
	b.WriteString("Into write-only arguments:\n")
	for _, mv := range c.Moved {
		b.WriteString("- " + mv + "\n")
	}
	if len(c.Ephemeral) > 0 {
		b.WriteString("Ephemeral now: " + strings.Join(c.Ephemeral, ", ") + "\n")
	}
	for _, n := range c.Notes {
		b.WriteString("Note: " + n + "\n")
	}
	if !in.Write {
		b.WriteString("Nothing written: call again with write=true.")
		return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("%d argument(s) to move", len(c.Moved))}
	}
	var paths []string
	for p := range c.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if env.Checkpoints != nil {
			env.Checkpoints.Snapshot(p)
		}
		if err := os.WriteFile(p, c.Files[p], 0o644); err != nil {
			return tools.Errorf("%v", err)
		}
	}
	t.E.Invalidate()
	fmt.Fprintf(&b, "Wrote %d file(s).", len(paths))
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("%d argument(s) moved to write-only", len(c.Moved)), Changed: paths}
}
