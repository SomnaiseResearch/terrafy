package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestDiffNeedsGit: the base version is a git revision, so a directory
// outside a repository is told so.
func TestDiffNeedsGit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("resource \"terraform_data\" \"a\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	_, err := runCmd(t, newRoot(), "diff", dir)
	if err == nil || !strings.Contains(err.Error(), "not in a git repository") {
		t.Fatalf("got %v", err)
	}
}

// TestDiffProvesARefactor runs a virtual plan on terraform_data, which
// needs no provider download: a rename with its moved block changes
// nothing (exit 0), a changed input does (exit 2).
func TestDiffProvesARefactor(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not installed")
	}
	if bin, err := terraform.Detect(context.Background(), "terraform"); err != nil || !atLeast111(bin.Version) {
		t.Skip("needs terraform 1.11 or later")
	}
	r := newReviewRepo(t)
	r.write("stack/main.tf", "resource \"terraform_data\" \"config\" {\n  input = \"v1\"\n}\n")
	r.commit("base")
	r.write("stack/main.tf", "resource \"terraform_data\" \"settings\" {\n  input = \"v1\"\n}\n\nmoved {\n  from = terraform_data.config\n  to   = terraform_data.settings\n}\n")
	out, err := runCmd(t, newRoot(), "diff", filepath.Join(r.dir, "stack"), "--base", "HEAD")
	if err != nil {
		t.Fatalf("a pure rename: %v\n%s", err, out)
	}
	if !strings.Contains(out, "terraform_data.config → terraform_data.settings (moved, nothing else changes)") || !strings.Contains(out, "No infrastructure changes") {
		t.Fatalf("output:\n%s", out)
	}
	r.write("stack/main.tf", "resource \"terraform_data\" \"settings\" {\n  input = \"v2\"\n}\n\nmoved {\n  from = terraform_data.config\n  to   = terraform_data.settings\n}\n")
	out, err = runCmd(t, newRoot(), "diff", filepath.Join(r.dir, "stack"), "--base", "HEAD")
	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("a changed input exits with 2: %v\n%s", err, out)
	}
	if !strings.Contains(out, `input: "v1" → "v2"`) {
		t.Fatalf("output:\n%s", out)
	}
}

func atLeast111(v string) bool {
	var major, minor int
	if _, err := fmt.Sscanf(v, "%d.%d", &major, &minor); err != nil {
		return false
	}
	return major > 1 || (major == 1 && minor >= 11)
}
