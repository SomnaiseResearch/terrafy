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
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// ExtractTool moves blocks of a module into a new child module, with moved
// blocks, and proves that nothing but moves happens.
type ExtractTool struct{ E *Engine }

func (ExtractTool) Name() string { return "tf_extract_module" }
func (ExtractTool) Description() string {
	return "Extract resources and module calls of a module (globs allowed) into a new child module that the module calls, without " +
		"destroying anything: a moved block for every object, the data sources and locals only they use move along, what they read " +
		"from the rest becomes variables passed by the call, what the rest reads from them becomes outputs (a list for count, a map " +
		"for for_each), depends_on on them points at the module, and aliased providers are passed. It then proves the refactor with " +
		"a virtual plan against the module as it is: the only change may be moves. write=false (default) shows the plan and the " +
		"proof; write=true writes the files when nothing stands in the way."
}
func (ExtractTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module to extract from; default the project root"},
"move":{"type":"array","items":{"type":"string"},"description":"Resources and module calls to extract, globs allowed: aws_vpc.main, aws_subnet.*, module.dns"},
"to":{"type":"string","description":"Directory of the new module, e.g. modules/network"},
"name":{"type":"string","description":"Name of the module call; default the directory's name"},
"write":{"type":"boolean","description":"Write the files (default false: show the plan and the proof)"}},
"required":["move","to"],"additionalProperties":false}`)
}
func (ExtractTool) Kind() tools.Kind { return tools.KindEdit }

type extractInput struct {
	Dir   string   `json:"dir"`
	Move  []string `json:"move"`
	To    string   `json:"to"`
	Name  string   `json:"name"`
	Write bool     `json:"write"`
}

func (t ExtractTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in extractInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	dir, _ := env.Resolve(in.Dir)
	to, _ := env.Resolve(in.To)
	a := tools.Action{Tool: "tf_extract_module", Kind: tools.KindExecute, Risk: tools.RiskNormal, Target: env.Rel(dir), RuleHint: "tf_extract_module",
		Summary: fmt.Sprintf("Plan extracting %s from %s into %s", strings.Join(in.Move, ", "), env.Rel(dir), env.Rel(to)),
		Reasons: []string{"plans a scratch copy with mocked providers to prove that only moves happen"}}
	if in.Write {
		a.Kind = tools.KindEdit
		a.Summary = fmt.Sprintf("Extract %s from %s into %s", strings.Join(in.Move, ", "), env.Rel(dir), env.Rel(to))
		a.Paths = []string{dir, to}
	}
	return a, nil
}

func (t ExtractTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in extractInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, inDir := env.Resolve(in.Dir)
	to, inTo := env.Resolve(in.To)
	if !inDir || !inTo {
		return tools.Errorf("both modules must be inside the project")
	}
	x, err := split.Extract(split.ExtractOptions{Dir: dir, Move: in.Move, To: to, Name: in.Name})
	if err != nil {
		return tools.Errorf("%v", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Extract into module %q (%s) from %s: %s\n", x.Name, env.Rel(to), env.Rel(dir), strings.Join(x.Moved, ", "))
	if len(x.Along) > 0 {
		fmt.Fprintf(&b, "Moves along (only the extracted blocks use them): %s\n", strings.Join(x.Along, ", "))
	}
	for _, p := range x.Inputs {
		fmt.Fprintf(&b, "Input %s = %s\n", p.Name, p.Value)
	}
	for _, p := range x.Outputs {
		fmt.Fprintf(&b, "Output %s = %s\n", p.Name, p.Value)
	}
	for _, p := range x.Problems {
		fmt.Fprintf(&b, "PROBLEM: %s\n", p)
	}
	for _, n := range x.Notes {
		fmt.Fprintf(&b, "Note: %s\n", n)
	}
	if len(x.Problems) > 0 {
		return &tools.Result{Content: env.Limit(b.String()), Summary: "extraction not possible", IsError: true}
	}
	proven := false
	if t.E.Runner.Bin != nil && !t.E.Runner.Bin.IsTofu() {
		vp, why := t.prove(ctx, dir, x)
		switch {
		case vp == nil:
			fmt.Fprintf(&b, "Not proven: %s\n", why)
		case len(vp.Errors) > 0:
			fmt.Fprintf(&b, "The extracted version does not plan: %s\n", strings.Join(vp.Errors, "; "))
			return &tools.Result{Content: env.Limit(b.String()), Summary: "extraction does not plan", IsError: true}
		case len(beyondMoves(vp, x.Along)) > 0:
			fmt.Fprintf(&b, "The virtual plan shows more than moves: %s\n", vp.Counts())
			for _, line := range beyondMoves(vp, x.Along) {
				fmt.Fprintf(&b, "  %s\n", line)
			}
			return &tools.Result{Content: env.Limit(b.String()), Summary: "extraction changes infrastructure", IsError: true}
		default:
			proven = true
			fmt.Fprintf(&b, "Proven: a virtual plan against the module as it is shows only moves (%s); no object is created, changed or destroyed.\n", vp.Counts())
		}
	}
	if !in.Write {
		b.WriteString("Nothing written: call again with write=true to write the files.")
		return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("extraction plan: %d moved", len(x.Moved))}
	}
	paths := make([]string, 0, len(x.Files))
	for p := range x.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var changed []string
	for _, p := range paths {
		if env.Checkpoints != nil {
			env.Checkpoints.Snapshot(p)
		}
		if x.Files[p] == nil {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return tools.Errorf("%v", err)
			}
			changed = append(changed, p)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return tools.Errorf("%v", err)
		}
		if err := os.WriteFile(p, x.Files[p], 0o644); err != nil {
			return tools.Errorf("%v", err)
		}
		changed = append(changed, p)
	}
	t.E.Invalidate()
	next := "Next: terraform init in " + env.Rel(dir) + " (the new module needs installing), then plan: it shows only moves."
	if !proven {
		next = "Next: terraform init in " + env.Rel(dir) + ", then plan and check that it shows only moves before anyone applies it."
	}
	fmt.Fprintf(&b, "Wrote %d files. %s", len(changed), next)
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("module extracted: %d moved", len(x.Moved)), Changed: changed}
}

// prove applies the extraction to a scratch copy of the project and plans
// it virtually against the project as it is.
func (t ExtractTool) prove(ctx context.Context, dir string, x *split.Extraction) (*terraform.VirtualPlan, string) {
	return virtualPlanWith(ctx, t.E, dir, x.Files)
}

// virtualPlanWith plans the root module dir of a scratch copy of the
// project with files written over it (nil removes a file) against the
// project as it is: what a refactor does before it is written.
func virtualPlanWith(ctx context.Context, e *Engine, dir string, files map[string][]byte) (*terraform.VirtualPlan, string) {
	rel, err := filepath.Rel(e.Root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, "the module is outside the project"
	}
	head, err := os.MkdirTemp("", "terrafy-refactor-")
	if err != nil {
		return nil, err.Error()
	}
	defer os.RemoveAll(head)
	if err := copyProject(e.Root, head); err != nil {
		return nil, err.Error()
	}
	for p, data := range files {
		r, err := filepath.Rel(e.Root, p)
		if err != nil || strings.HasPrefix(r, "..") {
			return nil, "a file of the change is outside the project"
		}
		target := filepath.Join(head, r)
		if data == nil {
			_ = os.Remove(target)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err.Error()
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return nil, err.Error()
		}
	}
	base, err := os.MkdirTemp("", "terrafy-refactor-base-")
	if err != nil {
		return nil, err.Error()
	}
	defer os.RemoveAll(base)
	if err := copyProject(e.Root, base); err != nil {
		return nil, err.Error()
	}
	vp, err := e.Runner.VirtualPlan(ctx, terraform.VirtualPlanOptions{HeadRoot: head, BaseRoot: base, Module: rel})
	if err != nil {
		return nil, "the virtual plan did not run: " + oneLine(err.Error(), 200)
	}
	if vp.Plan == nil && len(vp.Errors) > 0 {
		for _, e := range vp.Errors {
			if strings.HasPrefix(e, "base version: ") {
				return nil, "the module as it is does not plan with mocked providers: " + oneLine(strings.TrimPrefix(e, "base version: "), 200)
			}
		}
	}
	return vp, ""
}

// beyondMoves lists what a virtual plan does besides moving objects. A
// data source that moved into the module leaves the calling module: that
// is part of the move, not a change.
func beyondMoves(vp *terraform.VirtualPlan, along []string) []string {
	movedData := map[string]bool{}
	for _, a := range along {
		movedData[a] = true
	}
	var out []string
	for _, o := range vp.Objects {
		switch o.Action {
		case "create", "update", "replace", "delete":
			out = append(out, o.Action+" "+o.Address)
		}
	}
	for _, d := range vp.Data {
		if d.Action == "delete" && movedData[d.Address] {
			continue
		}
		out = append(out, "data source "+d.Action+" "+d.Address)
	}
	for _, o := range vp.Outputs {
		out = append(out, "output "+o.Action+" "+o.Name)
	}
	return out
}
