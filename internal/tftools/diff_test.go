package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestDiffToolNeedsTerraform: without a binary the tool says so instead of
// failing later, and its action runs programs in a scratch copy.
func TestDiffToolNeedsTerraform(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("resource \"terraform_data\" \"a\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Root: root, Runner: &terraform.Runner{}}
	env := &tools.Env{Root: root, WorkDir: root}
	a, err := DiffTool{E: e}.Describe(env, json.RawMessage(`{}`))
	if err != nil || a.Kind != tools.KindExecute || a.Risk != tools.RiskNormal {
		t.Fatalf("action %+v, %v", a, err)
	}
	res := DiffTool{E: e}.Run(context.Background(), env, json.RawMessage(`{}`))
	if !res.IsError || !strings.Contains(res.Content, "terraform") {
		t.Fatalf("result %+v", res)
	}
}

// TestDiffToolTurnBase: outside git, tf_diff compares with the files as
// they were when the turn began: a rename with its moved block in this
// turn shows as a move only.
func TestDiffToolTurnBase(t *testing.T) {
	bin, err := terraform.Detect(context.Background(), "terraform")
	if err != nil {
		t.Skip("terraform not installed")
	}
	var major, minor int
	if _, err := fmt.Sscanf(bin.Version, "%d.%d", &major, &minor); err != nil || major < 1 || (major == 1 && minor < 11) {
		t.Skip("needs terraform 1.11 or later")
	}
	root := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	main := filepath.Join(root, "main.tf")
	if err := os.WriteFile(main, []byte("resource \"terraform_data\" \"old\" {\n  input = \"x\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cp := tools.NewCheckpoints()
	cp.BeginTurn()
	cp.Snapshot(main)
	if err := os.WriteFile(main, []byte("resource \"terraform_data\" \"new\" {\n  input = \"x\"\n}\n\nmoved {\n  from = terraform_data.old\n  to   = terraform_data.new\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Root: root, Runner: &terraform.Runner{Bin: bin}}
	env := &tools.Env{Root: root, WorkDir: root, Checkpoints: cp, OutputLimit: 1 << 20}
	res := DiffTool{E: e}.Run(context.Background(), env, json.RawMessage(`{}`))
	if res.IsError || !strings.Contains(res.Content, "the start of this turn") || !strings.Contains(res.Content, "terraform_data.old → terraform_data.new (moved, nothing else changes)") {
		t.Fatalf("result:\n%s", res.Content)
	}
	if !strings.HasPrefix(res.Summary, "no infrastructure changes") {
		t.Errorf("summary %q", res.Summary)
	}
}
