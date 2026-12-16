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

func TestOfflinePlansAreForViewingOnly(t *testing.T) {
	root := t.TempDir()
	e := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	e.RememberViewPlan(root, &terraform.PlanResult{PlanFile: filepath.Join(root, "x.tfplan")})
	if e.LastPlan(root) != nil {
		t.Fatal("an offline plan became the plan tf_apply applies")
	}
	if e.ViewPlan(root) == nil {
		t.Fatal("the offline plan cannot be looked at")
	}
	env := &tools.Env{Root: root, WorkDir: root}
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("resource \"terraform_data\" \"x\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	res := PlanExplainTool{E: other}.Run(context.Background(), env, json.RawMessage(`{}`))
	if !res.IsError || !strings.Contains(res.Content, "run tf_plan first") {
		t.Fatalf("without a plan: %+v", res)
	}
}

// TestPlanExplainOnAnOfflinePlan plans the queues recorded in the sandbox
// offline after a rename and a setting, and explains the plan.
// TERRAFY_OFFLINE_PLAN_TEST=1, and no AWS credentials in the environment.
func TestPlanExplainOnAnOfflinePlan(t *testing.T) {
	if os.Getenv("TERRAFY_OFFLINE_PLAN_TEST") == "" {
		t.Skip("set TERRAFY_OFFLINE_PLAN_TEST=1 (downloads the AWS provider unless it is cached)")
	}
	bin, err := terraform.Detect(context.Background(), "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	src, _ := os.ReadFile("../terraform/testdata/offline/main.tf")
	state, _ := os.ReadFile("../terraform/testdata/offline/terraform.tfstate")
	root := t.TempDir()
	changed := strings.Replace(string(src), `"notify"]`, `"notify2"]`, 1)
	changed = strings.Replace(changed, "  name  = \"atlas-${var.queues[count.index]}\"", "  name  = \"atlas-${var.queues[count.index]}\"\n  visibility_timeout_seconds = 60", 1)
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "terraform.tfstate"), state, 0o600); err != nil {
		t.Fatal(err)
	}
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		home = t.TempDir()
	}
	cfg := config.Defaults()
	cfg.Terraform.PluginCacheDir = filepath.Join(home, "cache", "plugins")
	e := NewEngine(root, home, cfg, bin)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	for _, k := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_PROFILE", "AWS_SESSION_TOKEN"} {
		t.Setenv(k, "")
	}
	if res := (PlanTool{E: e}).Run(context.Background(), env, json.RawMessage(`{}`)); res.IsError || !strings.Contains(res.Content, "offline") {
		t.Fatalf("plan: %s", res.Content)
	}
	res := PlanExplainTool{E: e}.Run(context.Background(), env, json.RawMessage(`{}`))
	if !strings.Contains(res.Content, `replace aws_sqs_queue.worker[2] because of name`) {
		t.Errorf("overview:\n%s", res.Content)
	}
	res = PlanExplainTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"address":"aws_sqs_queue.worker[2]"}`))
	if !strings.Contains(res.Content, `name: "atlas-notify" -> "atlas-notify2" [forces replacement]`) || !strings.Contains(res.Content, "visibility_timeout_seconds: 30 -> 60") {
		t.Errorf("address:\n%s", res.Content)
	}
	res = PlanExplainTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"expression":"aws_sqs_queue.worker[2].arn"}`))
	if !strings.Contains(res.Content, "(known after apply)") || !strings.Contains(res.Content, "aws_sqs_queue.worker[2] is replaced in this plan") {
		t.Errorf("expression:\n%s", res.Content)
	}
	if e.LastPlan(root) != nil {
		t.Error("the offline plan can be applied")
	}
}
