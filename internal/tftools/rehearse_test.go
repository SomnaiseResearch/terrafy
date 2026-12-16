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

// TestRehearseNeedsADeployedVersion: a module that did not exist at the
// start of the turn has nothing to rehearse on, and the tool says to use
// sandbox_apply, without starting a sandbox.
func TestRehearseNeedsADeployedVersion(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	cp := tools.NewCheckpoints()
	cp.BeginTurn()
	cp.SnapshotTree(root)
	if err := os.MkdirAll(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app", "main.tf"), []byte("resource \"aws_sqs_queue\" \"q\" {\n  name = \"q\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	e.Runner.Bin = &terraform.Binary{Path: "terraform", Name: "terraform", Version: "1.13.1"}
	env := &tools.Env{Root: root, WorkDir: root, Checkpoints: cp, OutputLimit: 1 << 20}
	res := RehearseTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"dir":"app","base":"turn"}`))
	if !res.IsError || !strings.Contains(res.Content, "sandbox_apply tests a new module") {
		t.Fatalf("%+v", res)
	}
}
