package agent

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// namedTool is a tool with a name and a description, nothing else.
type namedTool struct{ name, desc string }

func (t namedTool) Name() string            { return t.name }
func (t namedTool) Description() string     { return t.desc }
func (t namedTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t namedTool) Kind() tools.Kind        { return tools.KindRead }
func (t namedTool) Describe(*tools.Env, json.RawMessage) (tools.Action, error) {
	return tools.Action{Tool: t.name}, nil
}
func (t namedTool) Run(context.Context, *tools.Env, json.RawMessage) *tools.Result {
	return &tools.Result{Content: "ok"}
}

func offeredNames(a *Agent) string {
	var names []string
	for _, s := range a.opts.Tools.Specs(a.offeredNow()) {
		names = append(names, s.Name)
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

// TestCompactTools: a model with a small context gets the core tools and
// tool_search, which loads more; a large one gets every tool.
func TestCompactTools(t *testing.T) {
	reg := tools.NewRegistry(namedTool{"read", "Read a file."}, namedTool{"tf_plan", "Plan."},
		namedTool{"tf_diff", "Virtual plan of a refactor against git. More."},
		namedTool{"sandbox_apply", "Apply in the sandbox. More."})
	a := New(Options{Tools: reg, Model: llm.ModelInfo{ContextWindow: 32_000}}, nil)
	reg.Add(a.ToolSearchTool())
	if got := offeredNames(a); got != "read,tf_plan,tool_search" {
		t.Fatalf("small context offers %s", got)
	}
	res := a.ToolSearchTool().Run(context.Background(), nil, json.RawMessage(`{"query":"virtual plan refactor"}`))
	if !strings.Contains(res.Content, "- tf_diff: Virtual plan of a refactor against git.") {
		t.Fatalf("search: %s", res.Content)
	}
	if got := offeredNames(a); !strings.Contains(got, "tf_diff") {
		t.Fatalf("tf_diff not loaded: %s", got)
	}
	if list := a.ToolSearchTool().Run(context.Background(), nil, json.RawMessage(`{"query":"*"}`)).Content; !strings.Contains(list, "sandbox_apply") || strings.Contains(list, "tf_diff") {
		t.Fatalf("list: %s", list)
	}
	big := New(Options{Tools: reg, Model: llm.ModelInfo{ContextWindow: 1_000_000}}, nil)
	if got := offeredNames(big); got != "read,sandbox_apply,tf_diff,tf_plan" {
		t.Fatalf("large context offers %s", got)
	}
	forced := New(Options{Tools: reg, Model: llm.ModelInfo{ContextWindow: 1_000_000}, ToolMode: ToolsCore}, nil)
	if got := offeredNames(forced); got != "read,tf_plan,tool_search" {
		t.Fatalf("core mode offers %s", got)
	}
}
