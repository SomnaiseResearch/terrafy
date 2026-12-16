package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/split"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// SplitTool moves part of a root module into a new root module and proves
// that the split changes nothing.
type SplitTool struct{ E *Engine }

func (SplitTool) Name() string { return "tf_split" }
func (SplitTool) Description() string {
	return "Split a big root module: move resources and module calls (globs allowed) into a new root module. The data sources, " +
		"locals and variables they use come along; values that cross become outputs and terraform_remote_state reads (a split " +
		"where each side reads the other is refused, with why); the old root gets removed blocks with destroy = false, the new one " +
		"import blocks for every instance in the state (by resource identity where the provider records one) and a backend with " +
		"its own key. It then proves the split in a scratch copy: both modules validate, and the state split in two plans offline " +
		"with no change (AWS). write=false (default) only shows the plan; write=true writes the files when nothing stands in the way."
}
func (SplitTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Root module to split"},
"move":{"type":"array","items":{"type":"string"},"description":"Resources and module calls to move: aws_vpc.main, module.network, aws_subnet.*"},
"to":{"type":"string","description":"Directory of the new root module (empty or new)"},
"state":{"type":"string","description":"State file to read the instances from (terraform state pull output); default the module's terraform.tfstate"},
"write":{"type":"boolean","description":"Write the files (default false: show the plan)"}},
"required":["move","to"],"additionalProperties":false}`)
}
func (SplitTool) Kind() tools.Kind { return tools.KindEdit }

type splitInput struct {
	Dir   string   `json:"dir"`
	Move  []string `json:"move"`
	To    string   `json:"to"`
	State string   `json:"state"`
	Write bool     `json:"write"`
}

func (t SplitTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in splitInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	dir, _ := env.Resolve(in.Dir)
	to, _ := env.Resolve(in.To)
	a := tools.Action{Tool: "tf_split", Kind: tools.KindExecute, Risk: tools.RiskNormal, Target: env.Rel(dir), RuleHint: "tf_split",
		Summary: fmt.Sprintf("Split %s into %s (%s)", env.Rel(dir), env.Rel(to), strings.Join(in.Move, ", ")),
		Reasons: []string{"validates and plans a scratch copy offline; the state is read for instance addresses and IDs"}}
	if in.Write {
		a.Kind = tools.KindEdit
		a.Summary = "Write the split of " + env.Rel(dir) + " into " + env.Rel(to)
		a.Paths = []string{dir, to}
	}
	return a, nil
}

func (t SplitTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in splitInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, inDir := env.Resolve(in.Dir)
	to, inTo := env.Resolve(in.To)
	if !inDir || !inTo {
		return tools.Errorf("both root modules must be inside the project")
	}
	state := in.State
	if state != "" {
		state, _ = env.Resolve(state)
	}
	plan, err := split.Analyze(split.Options{Dir: dir, Move: in.Move, To: to, State: state})
	if err != nil {
		return tools.Errorf("%v", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Split %s into %s: %s\n", env.Rel(dir), env.Rel(to), strings.Join(plan.Moved, ", "))
	if len(plan.Copied) > 0 {
		fmt.Fprintf(&b, "Copied along: %s\n", strings.Join(plan.Copied, ", "))
	}
	for _, l := range plan.Links {
		reader := env.Rel(dir)
		if !l.ToNew {
			reader = env.Rel(to)
		}
		fmt.Fprintf(&b, "Crosses: %s as output %s, read by %s in %s\n", l.Ref, l.Output, strings.Join(l.By, ", "), reader)
	}
	if len(plan.MovedOutputs) > 0 {
		fmt.Fprintf(&b, "Outputs that move: %s\n", strings.Join(plan.MovedOutputs, ", "))
	}
	fmt.Fprintf(&b, "Import blocks: %d\n", len(plan.Imports))
	for _, p := range plan.Problems {
		fmt.Fprintf(&b, "PROBLEM: %s\n", p)
	}
	for _, n := range plan.Notes {
		fmt.Fprintf(&b, "Note: %s\n", n)
	}
	if len(plan.Problems) > 0 {
		return &tools.Result{Content: env.Limit(b.String()), Summary: "split not possible", IsError: true}
	}
	if t.E.Runner.Bin != nil {
		proof, err := split.Prove(ctx, t.E.Runner, commonDir(t.E.Root, dir, to), plan)
		switch {
		case err != nil:
			fmt.Fprintf(&b, "Proof failed to run: %v\n", err)
		case !proof.Valid:
			fmt.Fprintf(&b, "The split does not validate: %s\n", strings.Join(proof.Errors, "; "))
			return &tools.Result{Content: env.Limit(b.String()), Summary: "split does not validate", IsError: true}
		case proof.Planned && len(proof.Changes) > 0:
			fmt.Fprintf(&b, "The plans against the split state would change: %s\n", strings.Join(proof.Changes, "; "))
			return &tools.Result{Content: env.Limit(b.String()), Summary: "split changes infrastructure", IsError: true}
		case proof.Planned:
			b.WriteString("Proven: both root modules validate, and planned offline against the state split in two, neither changes anything.\n")
		default:
			fmt.Fprintf(&b, "Both root modules validate; %s.\n", proof.Skipped)
		}
	}
	if !in.Write {
		b.WriteString("Nothing written: call again with write=true to write the files.")
		return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("split plan: %d moved", len(plan.Moved))}
	}
	paths := make([]string, 0, len(plan.Files))
	for p := range plan.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var changed []string
	for _, p := range paths {
		if env.Checkpoints != nil {
			env.Checkpoints.Snapshot(p)
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return tools.Errorf("%v", err)
		}
		if err := os.WriteFile(p, plan.Files[p], 0o644); err != nil {
			return tools.Errorf("%v", err)
		}
		changed = append(changed, p)
	}
	t.E.Invalidate()
	fmt.Fprintf(&b, "Wrote %d files. Next: terraform init in %s, plan both (the new root only imports, the old one only forgets); "+
		"the user applies them, the side that writes the shared outputs first.", len(changed), env.Rel(to))
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("split written: %d moved", len(plan.Moved)), Changed: changed}
}

// commonDir is the directory that holds all the paths.
func commonDir(paths ...string) string {
	root := filepath.Clean(paths[0])
	for _, p := range paths[1:] {
		p = filepath.Clean(p)
		for !strings.HasPrefix(p+string(filepath.Separator), root+string(filepath.Separator)) && root != filepath.Dir(root) {
			root = filepath.Dir(root)
		}
	}
	return root
}
