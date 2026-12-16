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

// RenameTool renames an object with every reference to it.
type RenameTool struct{ E *Engine }

func (RenameTool) Name() string { return "tf_rename" }
func (RenameTool) Description() string {
	return "Rename a resource, data source, module call, variable, local or output with every reference to it, instead of " +
		"editing by hand: references in the module (index and attribute kept, inside strings too), the modules that call it " +
		"(the inputs they pass, the outputs they read), its variable files, and the root modules that read an output through " +
		"terraform_remote_state; a resource or module call gets a moved block so nothing is destroyed, older moved blocks stay " +
		"as history and import blocks follow. A virtual plan of the result against the code as it is must show only moves. " +
		"write=false (default) shows the change and the proof; write=true writes it."
}
func (RenameTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module that declares the object; default the project root"},
"from":{"type":"string","description":"The object: aws_s3_bucket.logs, data.aws_ami.ubuntu, module.network, var.region, local.tags or output.vpc_id"},
"to":{"type":"string","description":"The new name, without type or prefix: audit_logs"},
"write":{"type":"boolean","description":"Write the files (default false: show the change and the proof)"}},
"required":["from","to"],"additionalProperties":false}`)
}
func (RenameTool) Kind() tools.Kind { return tools.KindEdit }

type renameInput struct {
	Dir   string `json:"dir"`
	From  string `json:"from"`
	To    string `json:"to"`
	Write bool   `json:"write"`
}

func (t RenameTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in renameInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	dir, _ := env.Resolve(in.Dir)
	a := tools.Action{Tool: "tf_rename", Kind: tools.KindExecute, Risk: tools.RiskNormal, Target: env.Rel(dir), RuleHint: "tf_rename",
		Summary: fmt.Sprintf("Plan renaming %s to %s in %s", in.From, in.To, env.Rel(dir)),
		Reasons: []string{"plans a scratch copy with mocked providers to prove that only moves happen"}}
	if in.Write {
		a.Kind = tools.KindEdit
		a.Summary = fmt.Sprintf("Rename %s to %s in %s", in.From, in.To, env.Rel(dir))
		a.Paths = []string{t.E.Root}
	}
	return a, nil
}

func (t RenameTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in renameInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, inside := env.Resolve(in.Dir)
	if !inside {
		return tools.Errorf("%s is outside the project", in.Dir)
	}
	ws := t.E.Workspace()
	r, err := split.Rename(split.RenameOptions{Dir: dir, From: in.From, To: in.To, Workspace: ws})
	if err != nil {
		return tools.Errorf("%v", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Rename %s to %s (%s):\n", r.From, r.To, r.Kind)
	for _, c := range r.Changes {
		fmt.Fprintf(&b, "- %s\n", c)
	}
	for _, p := range r.Problems {
		fmt.Fprintf(&b, "PROBLEM: %s\n", p)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "Note: %s\n", n)
	}
	if len(r.Problems) > 0 {
		return &tools.Result{Content: env.Limit(b.String()), Summary: "rename not possible", IsError: true}
	}
	proven := false
	if t.E.Runner.Bin != nil && !t.E.Runner.Bin.IsTofu() {
		roots := renameRoots(ws, dir)
		proven = len(roots) > 0
		for _, root := range roots {
			vp, why := virtualPlanWith(ctx, t.E, root, r.Files)
			switch {
			case vp == nil:
				fmt.Fprintf(&b, "Not proven in %s: %s\n", env.Rel(root), why)
				proven = false
			case len(vp.Errors) > 0:
				fmt.Fprintf(&b, "%s does not plan after the rename: %s\n", env.Rel(root), strings.Join(vp.Errors, "; "))
				return &tools.Result{Content: env.Limit(b.String()), Summary: "rename does not plan", IsError: true}
			default:
				if extra := beyondRename(vp, r, filepath.Clean(root) == filepath.Clean(dir)); len(extra) > 0 {
					fmt.Fprintf(&b, "The virtual plan of %s shows more than the rename: %s\n", env.Rel(root), strings.Join(extra, "; "))
					return &tools.Result{Content: env.Limit(b.String()), Summary: "rename changes infrastructure", IsError: true}
				}
				fmt.Fprintf(&b, "Proven in %s: %s, nothing created, changed or destroyed.\n", rootName(env.Rel(root)), vp.Counts())
			}
		}
	}
	if !in.Write {
		b.WriteString("Nothing written: call again with write=true to write the files.")
		return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("rename plan: %d file(s)", len(r.Files))}
	}
	paths := make([]string, 0, len(r.Files))
	for p := range r.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var changed []string
	for _, p := range paths {
		if env.Checkpoints != nil {
			env.Checkpoints.Snapshot(p)
		}
		if err := os.WriteFile(p, r.Files[p], 0o644); err != nil {
			return tools.Errorf("%v", err)
		}
		changed = append(changed, p)
	}
	t.E.Invalidate()
	if proven {
		fmt.Fprintf(&b, "Wrote %d file(s).", len(changed))
	} else {
		fmt.Fprintf(&b, "Wrote %d file(s). Plan before anyone applies: the rename was not proven.", len(changed))
	}
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("renamed %s to %s", r.From, r.To), Changed: changed}
}

// renameRoots are the root modules a rename in dir lands in: dir itself
// when it is one, else the roots that use it (at most three).
func renameRoots(ws *terraform.Workspace, dir string) []string {
	if m := ws.Find(dir); m != nil && m.Root {
		return []string{dir}
	}
	roots := ws.AffectedRoots([]string{dir})
	if len(roots) > maxCallerRoots {
		roots = roots[:maxCallerRoots]
	}
	return roots
}

// beyondRename lists what a virtual plan does besides the rename: moves
// are the rename, and so are a renamed root output and a renamed data
// source's read.
func beyondRename(vp *terraform.VirtualPlan, r *split.Renaming, own bool) []string {
	var out []string
	for _, o := range vp.Objects {
		switch o.Action {
		case "create", "update", "replace", "delete":
			out = append(out, o.Action+" "+o.Address)
		}
	}
	for _, d := range vp.Data {
		if r.Kind == "data" && own && (d.Address == r.From || d.Address == r.To) {
			continue
		}
		out = append(out, "data source "+d.Action+" "+d.Address)
	}
	oldOut, newOut := strings.TrimPrefix(r.From, "output."), strings.TrimPrefix(r.To, "output.")
	for _, o := range vp.Outputs {
		if r.Kind == "output" && own && (o.Name == oldOut && o.Action == "delete" || o.Name == newOut && o.Action == "create") {
			continue
		}
		out = append(out, "output "+o.Action+" "+o.Name)
	}
	return out
}
