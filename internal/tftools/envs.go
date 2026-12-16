package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// EnvsTool compares two environments of a project: two root modules
// (envs/stage, envs/prod) or two workspaces of one.
type EnvsTool struct{ E *Engine }

func (EnvsTool) Name() string { return "tf_envs" }
func (EnvsTool) Description() string {
	return "Compare two environments before promoting a change or to explain why one behaves differently: two root modules " +
		"(a=envs/stage, b=envs/prod) or two workspaces of one (a=infra, workspace_a=stage, workspace_b=prod). It reports " +
		"module versions and sources, provider constraints and locked versions, the Terraform version and backend, the input " +
		"values from the variable files (<workspace>.tfvars is found by itself), resources only one side's code declares, the " +
		"deployed objects only one side has, settings of deployed objects that differ (instance types, engine versions, " +
		"deletion protection), and secrets both states hold with the same value. Values that differ only by the environments' " +
		"names count as the same; secret values are never shown. Without a, it lists the environments it can compare."
}
func (EnvsTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"a":{"type":"string","description":"Root module of the first environment"},
"b":{"type":"string","description":"Root module of the second environment; default a (to compare two workspaces)"},
"workspace_a":{"type":"string","description":"Workspace of the first environment; default the selected one"},
"workspace_b":{"type":"string","description":"Workspace of the second environment; default the selected one"},
"var_files_a":{"type":"array","items":{"type":"string"},"description":"Variable files of the first environment, besides terraform.tfvars and *.auto.tfvars"},
"var_files_b":{"type":"array","items":{"type":"string"},"description":"Variable files of the second environment"},
"remote":{"type":"boolean","description":"Pull remote states to compare what is deployed (needs credentials for the backends)"}},
"additionalProperties":false}`)
}
func (EnvsTool) Kind() tools.Kind { return tools.KindRead }
func (t EnvsTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in envsInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	// As tf_query: local states through the mask need no approval, a
	// remote state needs the user's credentials.
	a := tools.Action{Tool: "tf_envs", Kind: tools.KindRead, Risk: tools.RiskSafe, Summary: "Compare environments", RuleHint: "tf_envs",
		Reasons: []string{"reads the code, variable files and local states of both environments, with secret values masked"}}
	if in.A == "" {
		a.Summary = "List the environments"
	}
	if in.Remote {
		a.Kind, a.Risk = tools.KindExecute, tools.RiskNormal
		a.Reasons = append(a.Reasons, "pulls remote states with your credentials (read-only)")
	}
	return a, nil
}

type envsInput struct {
	A          string   `json:"a"`
	B          string   `json:"b"`
	WorkspaceA string   `json:"workspace_a"`
	WorkspaceB string   `json:"workspace_b"`
	VarFilesA  []string `json:"var_files_a"`
	VarFilesB  []string `json:"var_files_b"`
	Remote     bool     `json:"remote"`
}

func (t EnvsTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in envsInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	for _, ws := range []string{in.WorkspaceA, in.WorkspaceB} {
		if ws != "" && (strings.ContainsAny(ws, `/\`) || ws == "." || ws == "..") {
			return tools.Errorf("%q is not a workspace name", ws)
		}
	}
	if in.A == "" {
		return t.list(env)
	}
	if in.B == "" {
		in.B = in.A
	}
	sideA, noteA, err := t.side(ctx, env, in.A, in.WorkspaceA, in.VarFilesA, in.Remote)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	sideB, noteB, err := t.side(ctx, env, in.B, in.WorkspaceB, in.VarFilesB, in.Remote)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	defer noteA.cleanup()
	defer noteB.cleanup()
	if sideA.Label == sideB.Label {
		if sideA.Module.Dir == sideB.Module.Dir {
			return tools.Errorf("both sides are %s: name two root modules, or two workspaces with workspace_a and workspace_b", sideA.Label)
		}
		sideA.Label, sideB.Label = env.Rel(sideA.Module.Dir), env.Rel(sideB.Module.Dir)
	}
	c, err := terraform.CompareEnvs(sideA.EnvSide, sideB.EnvSide)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	out := renderEnvComparison(c, sideA, sideB, noteA.why, noteB.why)
	shown, _ := textsafe.Reveal(out)
	return &tools.Result{Content: env.Limit(shown), Summary: fmt.Sprintf("%s vs %s: %d difference(s)", c.A, c.B, len(c.Differences))}
}

// envSide is one side with the facts the report needs besides the
// comparison.
type envSide struct {
	terraform.EnvSide
	rel       string
	workspace string
}

type stateNote struct {
	why     string
	cleanup func()
}

func (t EnvsTool) side(ctx context.Context, env *tools.Env, dir, workspace string, varFiles []string, remote bool) (envSide, stateNote, error) {
	note := stateNote{cleanup: func() {}}
	abs, inside := env.Resolve(dir)
	if !inside {
		return envSide{}, note, fmt.Errorf("%s is outside the project", dir)
	}
	m, err := terraform.ScanModule(abs)
	if err != nil {
		return envSide{}, note, err
	}
	if len(m.Files) == 0 {
		return envSide{}, note, fmt.Errorf("%s has no Terraform files", env.Rel(abs))
	}
	if workspace == "" {
		workspace = terraform.CurrentWorkspace(abs)
	}
	label := workspace
	if workspace == "default" {
		label = filepath.Base(abs)
		if env.Rel(abs) == "." {
			label = "root module"
		}
	}
	var files []string
	for _, f := range varFiles {
		p, inside := env.Resolve(f)
		if !inside {
			return envSide{}, note, fmt.Errorf("%s is outside the project", f)
		}
		files = append(files, p)
	}
	if len(varFiles) == 0 {
		files = terraform.WorkspaceVarFiles(abs, workspace)
	}
	statePath, cleanup, why := QueryTool(t).stateOf(ctx, abs, remote, workspace)
	note.cleanup = cleanup
	if statePath == "" {
		note.why = why
		if note.why == "" {
			note.why = "no state"
		}
	}
	return envSide{
		EnvSide:   terraform.EnvSide{Label: label, Module: m, VarFiles: files, StatePath: statePath, Loaded: t.E.Schemas.Cached(m)},
		rel:       env.Rel(abs),
		workspace: workspace,
	}, note, nil
}

// list names the environments of the project: root modules, with their
// workspaces and backend.
func (t EnvsTool) list(env *tools.Env) *tools.Result {
	var b strings.Builder
	n := 0
	for _, m := range t.E.Workspace().Modules {
		if !m.Root {
			continue
		}
		n++
		backend := m.Backend
		if backend == "" {
			backend = "local"
		}
		line := fmt.Sprintf("- %s (backend %s", rootName(env.Rel(m.Dir)), backend)
		if ws := terraform.LocalWorkspaces(m.Dir); len(ws) > 0 {
			line += ", workspaces default, " + strings.Join(ws, ", ")
		}
		if _, ok := terraform.LocalState(m.Dir); ok {
			line += ", local state"
		}
		b.WriteString(line + ")\n")
	}
	if n == 0 {
		return &tools.Result{Content: "No root module here.", Summary: "no environments"}
	}
	b.WriteString("\nCompare two root modules with a and b, or two workspaces of one with a, workspace_a and workspace_b.")
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("%d root module(s)", n)}
}

var envAreas = []struct{ key, title string }{
	{"modules", "Modules"},
	{"providers", "Providers"},
	{"terraform", "Terraform"},
	{"inputs", "Inputs"},
	{"code", "Resources in the code"},
	{"deployed", "Deployed"},
	{"secrets", "Secrets both environments share"},
}

func renderEnvComparison(c *terraform.EnvComparison, a, b envSide, whyA, whyB string) string {
	var out strings.Builder
	name := func(s envSide) string {
		if s.workspace != "default" {
			return fmt.Sprintf("%s (workspace %s)", rootName(s.rel), s.workspace)
		}
		return rootName(s.rel)
	}
	fmt.Fprintf(&out, "%s, as %s, against %s, as %s: %d difference(s).\n", name(a), c.A, name(b), c.B, len(c.Differences))
	if len(a.VarFiles) > 0 || len(b.VarFiles) > 0 {
		fmt.Fprintf(&out, "Variable files besides terraform.tfvars and *.auto.tfvars: %s for %s, %s for %s.\n",
			orNoFiles(a.VarFiles, a.Module.Dir), c.A, orNoFiles(b.VarFiles, b.Module.Dir), c.B)
	}
	by := map[string][]terraform.EnvDifference{}
	for _, d := range c.Differences {
		by[d.Area] = append(by[d.Area], d)
	}
	const perArea = 60
	for _, area := range envAreas {
		list := by[area.key]
		if area.key == "deployed" {
			if c.ObjectsA >= 0 && c.ObjectsB >= 0 {
				fmt.Fprintf(&out, "\nDeployed (%d object(s) in %s, %d in %s):\n", c.ObjectsA, c.A, c.ObjectsB, c.B)
				if len(list) == 0 {
					out.WriteString("- the same objects, with the same settings\n")
				}
			} else if len(list) == 0 {
				var why []string
				if whyA != "" {
					why = append(why, c.A+": "+whyA)
				}
				if whyB != "" {
					why = append(why, c.B+": "+whyB)
				}
				fmt.Fprintf(&out, "\nDeployed: not compared (%s).\n", strings.Join(why, "; "))
				continue
			}
			var onlyA, onlyB []string
			var settings []terraform.EnvDifference
			for _, d := range list {
				switch {
				case d.B == "(none)":
					onlyA = append(onlyA, d.Name)
				case d.A == "(none)":
					onlyB = append(onlyB, d.Name)
				default:
					settings = append(settings, d)
				}
			}
			if len(onlyA) > 0 {
				fmt.Fprintf(&out, "- only in %s: %s\n", c.A, joinCapped(onlyA, 40))
			}
			if len(onlyB) > 0 {
				fmt.Fprintf(&out, "- only in %s: %s\n", c.B, joinCapped(onlyB, 40))
			}
			for i, d := range settings {
				if i == perArea {
					fmt.Fprintf(&out, "- ... and %d more settings\n", len(settings)-perArea)
					break
				}
				fmt.Fprintf(&out, "- %s: %s in %s, %s in %s\n", d.Name, d.A, c.A, d.B, c.B)
			}
			continue
		}
		if len(list) == 0 {
			continue
		}
		out.WriteString("\n" + area.title + ":\n")
		for i, d := range list {
			if i == perArea {
				fmt.Fprintf(&out, "- ... and %d more\n", len(list)-perArea)
				break
			}
			switch {
			case area.key == "secrets":
				fmt.Fprintf(&out, "- %s: the same value in %s and %s; give each environment its own secret\n", d.Name, c.A, c.B)
			case d.A == "(sensitive)" && d.B == "(sensitive)":
				fmt.Fprintf(&out, "- %s: sensitive; the values differ\n", d.Name)
			case area.key == "code" && d.A == "(none)":
				fmt.Fprintf(&out, "- %s: only in %s%s\n", d.Name, c.B, where(d.Where))
			case area.key == "code" && d.B == "(none)":
				fmt.Fprintf(&out, "- %s: only in %s%s\n", d.Name, c.A, where(d.Where))
			case d.A == "(none)":
				fmt.Fprintf(&out, "- %s: only in %s (%s)%s\n", d.Name, c.B, d.B, where(d.Where))
			case d.B == "(none)":
				fmt.Fprintf(&out, "- %s: only in %s (%s)%s\n", d.Name, c.A, d.A, where(d.Where))
			default:
				fmt.Fprintf(&out, "- %s: %s in %s, %s in %s%s\n", d.Name, d.A, c.A, d.B, c.B, where(d.Where))
			}
		}
	}
	if len(by["modules"])+len(by["providers"]) > 0 {
		out.WriteString("\nTo align versions, tf_module_upgrade and tf_upgrade show what each upgrade breaks; tf_plan in the target environment shows what it does to its objects.")
	}
	return strings.TrimRight(out.String(), "\n")
}

func where(w string) string {
	if w == "" {
		return ""
	}
	return ", at " + w
}

func orNoFiles(files []string, dir string) string {
	if len(files) == 0 {
		return "none"
	}
	var rel []string
	for _, f := range files {
		if r, err := filepath.Rel(dir, f); err == nil {
			f = r
		}
		rel = append(rel, filepath.ToSlash(f))
	}
	return strings.Join(rel, ", ")
}

func joinCapped(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:n], ", ") + fmt.Sprintf(" and %d more", len(items)-n)
}
