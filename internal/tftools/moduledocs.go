package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/graph"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// ModuleDocsTool writes a module's reference into its README.
type ModuleDocsTool struct{ E *Engine }

func (ModuleDocsTool) Name() string { return "tf_module_docs" }
func (ModuleDocsTool) Description() string {
	return "Write a module's reference into its README.md, from the code: requirements, providers, module calls, resources, " +
		"inputs (type, default, required, description) and outputs, and a Mermaid diagram of what depends on what. It goes " +
		"between the markers terraform-docs uses (<!-- BEGIN_TF_DOCS --> and <!-- END_TF_DOCS -->), so the rest of the README " +
		"stays and a pipeline that runs terraform-docs keeps working; a README without them gets the section appended, a module " +
		"without one gets a new README. Run it after changing a module's interface."
}
func (ModuleDocsTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module directory; default the project root"},
"diagram":{"type":"boolean","description":"Include the Mermaid dependency diagram (default true)"},
"write":{"type":"boolean","description":"Write README.md (default true); false only shows the section"}},
"additionalProperties":false}`)
}
func (ModuleDocsTool) Kind() tools.Kind { return tools.KindEdit }

type moduleDocsInput struct {
	Dir     string `json:"dir"`
	Diagram *bool  `json:"diagram"`
	Write   *bool  `json:"write"`
}

func (t ModuleDocsTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in moduleDocsInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	dir, _ := env.Resolve(in.Dir)
	if in.Write != nil && !*in.Write {
		return tools.Action{Tool: "tf_module_docs", Kind: tools.KindRead, Risk: tools.RiskSafe, Summary: "Show the reference of " + env.Rel(dir)}, nil
	}
	return tools.Action{Tool: "tf_module_docs", Kind: tools.KindEdit, Risk: tools.RiskNormal, Target: env.Rel(dir), RuleHint: "tf_module_docs",
		Summary: "Write the reference of " + env.Rel(dir) + " into its README.md", Paths: []string{filepath.Join(dir, "README.md")}}, nil
}

func (t ModuleDocsTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in moduleDocsInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	diagram := ""
	note := ""
	if in.Diagram == nil || *in.Diagram {
		if g, err := graph.Build(dir); err == nil && len(g.Nodes) > 0 {
			if len(g.Nodes) <= 60 {
				diagram = graph.Mermaid(g)
			} else {
				note = fmt.Sprintf(" The diagram is left out: %d objects make it unreadable.", len(g.Nodes))
			}
		}
	}
	docs := terraform.ModuleDocs(m, diagram)
	if in.Write != nil && !*in.Write {
		return &tools.Result{Content: env.Limit(docs), Summary: "module reference"}
	}
	path := filepath.Join(dir, "README.md")
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return tools.Errorf("%v", err)
	}
	title := filepath.Base(dir)
	if env.Rel(dir) == "." {
		title = filepath.Base(t.E.Root)
	}
	next := terraform.SpliceDocs(string(old), docs, title)
	if next == string(old) {
		return &tools.Result{Content: "README.md is up to date." + note, Summary: "docs unchanged"}
	}
	if env.Checkpoints != nil {
		env.Checkpoints.Snapshot(path)
	}
	if err := os.WriteFile(path, []byte(next), 0o644); err != nil {
		return tools.Errorf("%v", err)
	}
	how := "updated the section between the terraform-docs markers"
	switch {
	case len(old) == 0:
		how = "wrote a new README.md"
	case !containsMarkers(string(old)):
		how = "appended the reference to README.md"
	}
	return &tools.Result{Content: fmt.Sprintf("%s: %s (%d inputs, %d outputs).%s", env.Rel(path), how, len(m.Variables), len(m.Outputs), note),
		Summary: "docs written", Changed: []string{path}}
}

func containsMarkers(s string) bool {
	return strings.Contains(s, terraform.DocsBegin) && strings.Contains(s, terraform.DocsEnd)
}
