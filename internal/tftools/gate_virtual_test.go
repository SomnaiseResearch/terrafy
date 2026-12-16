package tftools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestGateVirtualPlan: the gate plans a change against the module as the
// turn found it, proves a pure refactor and tells the agent what an
// update does to existing objects.
func TestGateVirtualPlan(t *testing.T) {
	if moveFrom("moved {\n  from = a.b\n  to   = c.d\n}") != "a.b" {
		t.Fatal("moveFrom")
	}
	bin, err := terraform.Detect(context.Background(), "terraform")
	if err != nil {
		t.Skip("terraform not installed")
	}
	var major, minor int
	if _, err := fmt.Sscanf(bin.Version, "%d.%d", &major, &minor); err != nil || major < 1 || (major == 1 && minor < 11) {
		t.Skip("needs terraform 1.11 or later")
	}
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	main := filepath.Join(dir, "main.tf")
	write := func(src string) {
		if err := os.WriteFile(main, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Defaults()
	cfg.Gate.Security = false
	cfg.Gate.Lint = false
	e := NewEngine(dir, t.TempDir(), cfg, bin)
	check := func(before, after string) string {
		write(before)
		cp := tools.NewCheckpoints()
		cp.BeginTurn()
		cp.SnapshotTree(dir)
		write(after)
		env := &tools.Env{Root: dir, WorkDir: dir, Files: tools.NewFileTracker(), Checkpoints: cp}
		text, _ := (&Gate{E: e, Env: env}).CheckModule(context.Background(), dir, nil, nil)
		return text
	}
	text := check("resource \"terraform_data\" \"old\" {\n  input = \"a\"\n}\n",
		"resource \"terraform_data\" \"new\" {\n  input = \"a\"\n}\n\nmoved {\n  from = terraform_data.old\n  to   = terraform_data.new\n}\n")
	if !strings.Contains(text, "refactor proven: 0 to add, 0 to change, 0 to destroy; 1 moved") {
		t.Errorf("a pure rename is proven:\n%s", text)
	}
	text = check("resource \"terraform_data\" \"old\" {\n  input = \"a\"\n}\n", "resource \"terraform_data\" \"new\" {\n  input = \"a\"\n}\n")
	if !strings.Contains(text, "terraform_data.old") || strings.Contains(text, "look like the same object") {
		t.Errorf("a rename without a moved block is reported once, by the destroy check:\n%s", text)
	}
	text = check("resource \"terraform_data\" \"keep\" {\n  input = \"a\"\n}\n\noutput \"id\" {\n  value = terraform_data.keep.id\n}\n", "resource \"terraform_data\" \"keep\" {\n  input = \"a\"\n}\n")
	if !strings.Contains(text, "the change removes the output(s) id of this root module") {
		t.Errorf("a removed root output is not named:\n%s", text)
	}
	text = check("resource \"terraform_data\" \"keep\" {\n  input = \"a\"\n}\n", "resource \"terraform_data\" \"keep\" {\n  input = \"b\"\n}\n")
	if !strings.Contains(text, "what the change does to existing objects") || !strings.Contains(text, "update terraform_data.keep (input)") {
		t.Errorf("the update is named:\n%s", text)
	}
}
