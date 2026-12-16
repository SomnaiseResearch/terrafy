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

// TestExistingSeesFilesTheShellDeleted: a file removed through the shell is
// not in the checkpoints, but the turn's snapshot of the Terraform files
// knows its resources, so the destroy check sees them.
func TestExistingSeesFilesTheShellDeleted(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	db := filepath.Join(dir, "db.tf")
	if err := os.WriteFile(db, []byte(`resource "aws_db_instance" "main" {}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(`resource "aws_sqs_queue" "q" {}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cp := tools.NewCheckpoints()
	cp.BeginTurn()
	cp.SnapshotTree(dir)
	if err := os.Remove(db); err != nil { // as rm db.tf in the shell would
		t.Fatal(err)
	}
	g := &Gate{Env: &tools.Env{Root: dir, Checkpoints: cp}}
	ex, ok := g.existingFor(context.Background(), dir)
	if !ok {
		t.Fatal("no baseline")
	}
	if _, has := ex.Resources["aws_db_instance.main"]; !has {
		t.Fatalf("the deleted database is missing from the baseline: %+v", ex)
	}
}
