package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func planResult(t *testing.T, changes string) *terraform.PlanResult {
	t.Helper()
	var p tfjson.Plan
	if err := json.Unmarshal([]byte(`{"format_version":"1.2","resource_changes":`+changes+`}`), &p); err != nil {
		t.Fatal(err)
	}
	return &terraform.PlanResult{Plan: &p}
}

const (
	replaceDB = `[{"address":"aws_db_instance.main","type":"aws_db_instance","change":{"actions":["delete","create"],"before":{},"after":{"engine_version":"16"},"replace_paths":[["engine_version"]]}}]`
	updateDB  = `[{"address":"aws_db_instance.main","type":"aws_db_instance","change":{"actions":["update"],"before":{},"after":{"engine_version":"15"}}}]`
)

func TestSincePrevious(t *testing.T) {
	got := sincePrevious(planResult(t, replaceDB), planResult(t, updateDB))
	if !strings.Contains(got, "Since the previous plan of this module:\n- aws_db_instance.main: replace in the previous plan, update in this one; replaced in the previous plan because of engine_version") {
		t.Errorf("%q", got)
	}
	if got := sincePrevious(planResult(t, updateDB), planResult(t, updateDB)); !strings.Contains(got, "the same changes") {
		t.Errorf("%q", got)
	}
	other := planResult(t, updateDB)
	other.Workspace = "prod"
	if got := sincePrevious(planResult(t, replaceDB), other); got != "" {
		t.Errorf("plans of two workspaces compared: %q", got)
	}
	if sincePrevious(nil, planResult(t, updateDB)) != "" {
		t.Error("no previous plan")
	}
}

func TestPlanCompareTool(t *testing.T) {
	root := t.TempDir()
	stage, prod := filepath.Join(root, "envs", "stage"), filepath.Join(root, "envs", "prod")
	for _, d := range []string{stage, prod} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	run := func(in string) *tools.Result {
		return PlanCompareTool{E: e}.Run(context.Background(), env, json.RawMessage(in))
	}
	if res := run(`{"dir":"envs/stage"}`); !res.IsError || !strings.Contains(res.Content, "run tf_plan first") {
		t.Fatalf("%+v", res)
	}
	e.RememberPlan(stage, planResult(t, replaceDB))
	if res := run(`{"dir":"envs/stage"}`); !res.IsError || !strings.Contains(res.Content, "no previous plan") {
		t.Fatalf("%+v", res)
	}
	e.RememberPlan(stage, planResult(t, updateDB))
	res := run(`{"dir":"envs/stage"}`)
	if res.IsError || !strings.Contains(res.Content, "aws_db_instance.main: replace in the previous plan, update in the latest") {
		t.Fatalf("%+v", res)
	}
	// Two environments: the same change replaces the database in prod.
	e.RememberPlan(prod, planResult(t, replaceDB))
	res = run(`{"dir":"envs/stage","with":"envs/prod"}`)
	if res.IsError || !strings.Contains(res.Content, "aws_db_instance.main: update in envs/stage, replace in envs/prod; replaced in envs/prod because of engine_version") {
		t.Fatalf("%+v", res)
	}
	// A plan file, as from CI.
	file := filepath.Join(root, "ci-plan.json")
	if err := os.WriteFile(file, []byte(`{"format_version":"1.2","resource_changes":`+updateDB+`}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := run(`{"dir":"envs/stage","with":"ci-plan.json"}`); res.IsError || !strings.Contains(res.Content, "change the same objects the same way") {
		t.Fatalf("%+v", res)
	}
	a, err := PlanCompareTool{E: e}.Describe(env, json.RawMessage(`{"dir":"envs/stage","with":"/etc/plan.json"}`))
	if err != nil || a.Risk != tools.RiskNormal || len(a.Outside) != 1 {
		t.Errorf("a plan file outside the project: %+v %v", a, err)
	}
}
