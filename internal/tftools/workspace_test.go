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
