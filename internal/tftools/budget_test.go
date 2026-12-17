package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// fakeInfracost puts an infracost on PATH that prints base for the copy of
// the module as the turn found it and head otherwise, and counts its runs
// in the returned file.
func fakeInfracost(t *testing.T, base, head string) string {
	t.Helper()
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	for name, out := range map[string]string{"base.json": base, "head.json": head} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\necho run >> '" + runs + "'\ncase \"$*\" in\n*terrafy-cost-base*) cat '" + dir + "/base.json' ;;\n*) cat '" + dir + "/head.json' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "infracost"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("INFRACOST_API_KEY", "test")
	return runs
}

const (
	cheapBase  = `{"currency":"USD","totalMonthlyCost":"20","projects":[{"diff":{"resources":[{"name":"aws_s3_bucket.logs","monthlyCost":"20"}]}}]}`
	priceyHead = `{"currency":"USD","totalMonthlyCost":"360","projects":[{"diff":{"resources":[{"name":"aws_s3_bucket.logs","monthlyCost":"20"},{"name":"aws_db_instance.main","monthlyCost":"340"}]}}]}`
	cheapHead  = `{"currency":"USD","totalMonthlyCost":"32.4","projects":[{"diff":{"resources":[{"name":"aws_s3_bucket.logs","monthlyCost":"32.4"}]}}]}`
)

// budgetModule writes a module, snapshots it as the turn's start when
// snapshot is set, and changes it.
func budgetModule(t *testing.T, c config.Cost, snapshot, existed bool) (*Gate, string) {
	t.Helper()
	root := t.TempDir()
	main := filepath.Join(root, "main.tf")
	cp := tools.NewCheckpoints()
	if existed {
		if err := os.WriteFile(main, []byte("resource \"aws_s3_bucket\" \"logs\" {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if snapshot {
		cp.SnapshotTree(root)
	}
	if err := os.WriteFile(main, []byte("resource \"aws_s3_bucket\" \"logs\" {}\nresource \"aws_db_instance\" \"main\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Cost = c
	e := NewEngine(root, t.TempDir(), cfg, nil)
	env := &tools.Env{Root: root, WorkDir: root}
	if snapshot {
		env.Checkpoints = cp
	}
	return &Gate{E: e, Env: env}, root
}

func TestBudgetBlocksAnExpensiveChange(t *testing.T) {
	runs := fakeInfracost(t, cheapBase, priceyHead)
	g, root := budgetModule(t, config.Cost{Infracost: "auto", MaxMonthlyIncrease: 100}, true, true)
	found, status, detail := g.budgetFindings(context.Background(), root)
	if status != "fail" || detail != "+340.00 USD/month" || len(found) != 1 || !found[0].blocking {
		t.Fatalf("%v %s %s", found, status, detail)
	}
	for _, want := range []string{"raises the monthly cost by 340.00 USD, more than the 100.00 USD one change may add", "(20.00 to 360.00)", "aws_db_instance.main +340.00", "max_monthly_increase"} {
		if !strings.Contains(found[0].text, want) {
			t.Errorf("missing %q in %s", want, found[0].text)
		}
	}
	if strings.Contains(found[0].text, "aws_s3_bucket.logs") {
		t.Errorf("an unchanged resource is listed: %s", found[0].text)
	}
	// The same change is priced once: head and base.
	g.budgetFindings(context.Background(), root)
	if data, _ := os.ReadFile(runs); strings.Count(string(data), "run") != 2 {
		t.Errorf("infracost ran %d times", strings.Count(string(data), "run"))
	}
}

func TestBudgetNotesACheapChange(t *testing.T) {
	fakeInfracost(t, cheapBase, cheapHead)
	g, root := budgetModule(t, config.Cost{Infracost: "auto", MaxMonthlyIncrease: 100, MaxMonthlyTotal: 500}, true, true)
	found, status, detail := g.budgetFindings(context.Background(), root)
	if status != "pass" || detail != "+12.40 USD/month" || len(found) != 1 || found[0].blocking || !strings.Contains(found[0].text, "Tell the user what the change costs") {
		t.Fatalf("%v %s %s", found, status, detail)
	}
	// Over the total, though the change itself is small.
	g, root = budgetModule(t, config.Cost{Infracost: "auto", MaxMonthlyTotal: 30}, true, true)
	found, status, _ = g.budgetFindings(context.Background(), root)
	if status != "fail" || !strings.Contains(found[0].text, "the module would cost 32.40 USD per month, more than the limit of 30.00 USD") {
		t.Fatalf("%v %s", found, status)
	}
	// Off means off.
	g, root = budgetModule(t, config.Cost{Infracost: "off", MaxMonthlyTotal: 30}, true, true)
	if _, status, _ := g.budgetFindings(context.Background(), root); status != "" {
		t.Errorf("priced with Infracost off: %s", status)
	}
}

func TestBudgetOfANewModuleAndWithoutSnapshot(t *testing.T) {
	fakeInfracost(t, cheapBase, priceyHead)
	// New in this turn: the whole module is the change.
	g, root := budgetModule(t, config.Cost{Infracost: "auto", MaxMonthlyIncrease: 100}, true, false)
	found, status, detail := g.budgetFindings(context.Background(), root)
	if status != "fail" || detail != "+360.00 USD/month" || !strings.Contains(found[0].text, "raises the monthly cost by 360.00 USD") {
		t.Fatalf("new module: %v %s %s", found, status, detail)
	}
	// Without a snapshot only the total is known: the increase is not
	// judged, the total is.
	g, root = budgetModule(t, config.Cost{Infracost: "auto", MaxMonthlyIncrease: 100}, false, true)
	if found, status, _ := g.budgetFindings(context.Background(), root); status != "pass" || len(found) != 0 {
		t.Fatalf("no snapshot, increase limit: %v %s", found, status)
	}
	g, root = budgetModule(t, config.Cost{Infracost: "auto", MaxMonthlyTotal: 300}, false, true)
	found, status, _ = g.budgetFindings(context.Background(), root)
	if status != "fail" || !strings.Contains(found[0].text, "the module would cost 360.00 USD per month") {
		t.Fatalf("no snapshot, total limit: %v %s", found, status)
	}
}

func TestApplyRefusesAPlanOverTheBudget(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("resource \"aws_db_instance\" \"main\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Target = "cloud"
	e := NewEngine(root, t.TempDir(), cfg, nil)
	e.Target = func() string { return "cloud" }
	e.rememberBudget(root, []string{"it raises the monthly cost by 340.00 USD, more than the 100.00 USD one change may add"})
	a, err := ApplyTool{E: e}.Describe(&tools.Env{Root: root, WorkDir: root}, json.RawMessage(`{}`))
	if err != nil || a.Risk != tools.RiskForbidden || !strings.Contains(strings.Join(a.Reasons, " "), "over the team's budget") {
		t.Fatalf("%+v %v", a, err)
	}
	res := ApplyTool{E: e}.Run(context.Background(), &tools.Env{Root: root, WorkDir: root}, json.RawMessage(`{}`))
	if !res.IsError || !strings.Contains(res.Content, "over the team's budget") {
		t.Fatalf("%+v", res)
	}
}

func TestBudgetLines(t *testing.T) {
	old := costAvailable
	costAvailable = func() bool { return true }
	defer func() { costAvailable = old }()
	lines := BudgetLines(config.Cost{Infracost: "auto", MaxMonthlyIncrease: 100})
	if len(lines) != 1 || !strings.Contains(lines[0], "one change may raise a module's monthly cost by at most 100.00") || !strings.Contains(lines[0], "blocks one over the limits") {
		t.Errorf("%v", lines)
	}
	if BudgetLines(config.Cost{Infracost: "auto"}) != nil {
		t.Error("lines without a budget")
	}
}
