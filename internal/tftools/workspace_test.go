package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestPlanNamesTheWorkspace: with CLI workspaces, a plan says which one it
// planned, and a chosen one is planned and kept for the apply.
func TestPlanNamesTheWorkspace(t *testing.T) {
	bin, err := terraform.Detect(context.Background(), "terraform")
	if err != nil {
		t.Skip("terraform not installed")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("resource \"terraform_data\" \"x\" {\n  input = terraform.workspace\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), bin)
	ctx := context.Background()
	if out, err := e.Runner.Init(ctx, root, false, false, nil); err != nil || out.ExitCode != 0 {
		t.Fatalf("init: %v", err)
	}
	if out, err := e.Runner.Run(ctx, root, []string{"workspace", "new", "stage"}, terraform.RunOptions{}); err != nil || out.ExitCode != 0 {
		t.Fatalf("workspace new: %v", err)
	}
	if out, err := e.Runner.Run(ctx, root, []string{"workspace", "select", "default"}, terraform.RunOptions{}); err != nil || out.ExitCode != 0 {
		t.Fatalf("workspace select: %v", err)
	}
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := PlanTool{E: e}.Run(ctx, env, json.RawMessage(`{}`))
	if res.IsError || !strings.HasPrefix(res.Content, "Workspace: default\n") {
		t.Fatalf("default: %+v", res)
	}
	res = PlanTool{E: e}.Run(ctx, env, json.RawMessage(`{"workspace":"stage"}`))
	if res.IsError || !strings.HasPrefix(res.Content, "Workspace: stage\n") {
		t.Fatalf("stage: %+v", res)
	}
	if p := e.LastPlan(root); p == nil || p.Workspace != "stage" {
		t.Fatalf("the plan does not keep its workspace: %+v", p)
	}
	if ws := terraform.CurrentWorkspace(root); ws != "default" {
		t.Errorf("planning stage selected %s", ws)
	}
}

// TestPlanUsesTheWorkspaceVariableFile: env/stage.tfvars is what the team
// passes for the stage workspace; a plan of stage without var_files uses
// it, says so, and var_files overrides it.
func TestPlanUsesTheWorkspaceVariableFile(t *testing.T) {
	bin, err := terraform.Detect(context.Background(), "terraform")
	if err != nil {
		t.Skip("terraform not installed")
	}
	root := t.TempDir()
	files := map[string]string{
		"main.tf":          "variable \"size\" {\n  type = string\n}\n\nresource \"terraform_data\" \"x\" {\n  input = var.size\n}\n\noutput \"size\" {\n  value = var.size\n}\n",
		"env/stage.tfvars": "size = \"small\"\n",
		"other.tfvars":     "size = \"large\"\n",
	}
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), bin)
	ctx := context.Background()
	if out, err := e.Runner.Init(ctx, root, false, false, nil); err != nil || out.ExitCode != 0 {
		t.Fatalf("init: %v", err)
	}
	if out, err := e.Runner.Run(ctx, root, []string{"workspace", "new", "stage"}, terraform.RunOptions{}); err != nil || out.ExitCode != 0 {
		t.Fatalf("workspace new: %v", err)
	}
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := PlanTool{E: e}.Run(ctx, env, json.RawMessage(`{"workspace":"stage"}`))
	if res.IsError || !strings.Contains(res.Content, "Variable files for workspace stage: env/stage.tfvars") {
		t.Fatalf("stage without var_files: %+v", res)
	}
	if p := e.LastPlan(root); p == nil || !strings.Contains(planOutput(t, e, root), `"small"`) {
		t.Fatalf("the plan did not use env/stage.tfvars")
	}
	res = PlanTool{E: e}.Run(ctx, env, json.RawMessage(`{"workspace":"stage","var_files":["other.tfvars"]}`))
	if res.IsError || strings.Contains(res.Content, "Variable files for workspace") || !strings.Contains(planOutput(t, e, root), `"large"`) {
		t.Fatalf("var_files did not override: %+v", res)
	}
}

// planOutput is the planned value of output size in the last plan's JSON.
func planOutput(t *testing.T, e *Engine, dir string) string {
	t.Helper()
	p := e.LastPlan(dir)
	if p == nil {
		return ""
	}
	data, err := os.ReadFile(p.PlanFile + ".json")
	if err != nil {
		data, err = os.ReadFile(strings.TrimSuffix(p.PlanFile, ".tfplan") + ".tfplan.json")
	}
	if err != nil {
		t.Fatalf("plan JSON: %v", err)
	}
	var plan struct {
		PlannedValues struct {
			Outputs map[string]struct {
				Value any `json:"value"`
			} `json:"outputs"`
		} `json:"planned_values"`
	}
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	v, _ := json.Marshal(plan.PlannedValues.Outputs["size"].Value)
	return string(v)
}
