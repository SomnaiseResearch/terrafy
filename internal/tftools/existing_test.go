package tftools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestExistingUsesTheTurnWhenGitHasNothing: a module written in an earlier
// turn and not committed yet still has a baseline: the files as they were
// when this turn began.
func TestExistingUsesTheTurnWhenGitHasNothing(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	f := filepath.Join(dir, "main.tf")
	if err := os.WriteFile(f, []byte(`resource "aws_db_instance" "main" {}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cp := tools.NewCheckpoints()
	cp.BeginTurn()
	cp.Snapshot(f)
	if err := os.WriteFile(f, []byte(`resource "aws_db_instance" "primary" {}`), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &Gate{Env: &tools.Env{Root: dir, Checkpoints: cp}}
	ex, ok := g.existingFor(context.Background(), dir)
	if !ok {
		t.Fatal("no baseline")
	}
	if _, has := ex.Resources["aws_db_instance.main"]; !has {
		t.Fatalf("the renamed database is missing from the baseline: %+v", ex)
	}
}
