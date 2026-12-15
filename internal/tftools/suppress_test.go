package tftools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestSuppressionsComparedWithGit: outside a turn (terrafy review, check)
// a suppression that was already committed is not new.
func TestSuppressionsComparedWithGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	f := filepath.Join(dir, "main.tf")
	old := "# tfsec:ignore:aws-s3-enable-logging\nresource \"aws_s3_bucket\" \"b\" {}\n"
	if err := os.WriteFile(f, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "main.tf")
	run("commit", "-q", "-m", "x")
	if err := os.WriteFile(f, []byte(old+"# checkov:skip=CKV_AWS_18\nresource \"aws_s3_bucket\" \"c\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &Gate{Env: &tools.Env{Root: dir, Checkpoints: tools.NewCheckpoints()}}
	orig, known := g.before(context.Background(), f)
	if !known || orig != old {
		t.Fatalf("before = %q, %v; want the committed content", orig, known)
	}
}
