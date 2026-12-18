package cli

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// exitCode is the process exit code a command's error gives: 0 without an
// error, the code of an exitError, else 1.
func exitCode(err error) int {
	var ee exitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		return ee.code
	}
	return 1
}

// TestReviewFailOnDestroy: a destroy of an existing object is a warning in
// a review (exit 0) unless --fail-on-destroy makes it block (exit 2), for
// destroys the gate finds, modules the branch deletes and replacements a
// virtual plan shows. Changes that destroy nothing still pass with it.
func TestReviewFailOnDestroy(t *testing.T) {
	r := newReviewRepo(t)
	r.write("app/main.tf", "resource \"terraform_data\" \"a\" {\n  input = \"a\"\n}\n")
	r.write("old/main.tf", "resource \"terraform_data\" \"old\" {\n  input = \"old\"\n}\n")
	r.write("web/main.tf", "output \"name\" {\n  value = \"web\"\n}\n")
	r.commit("base")

	r.git("checkout", "-q", "-b", "harmless")
	r.write("web/main.tf", "output \"name\" {\n  value = \"www\"\n}\n")
	r.commit("harmless")
	if out, err := review(t, r.dir, "--base", "main", "--fail-on-destroy", "--virtual-plans", "0"); exitCode(err) != 0 {
		t.Errorf("a change without destroys: got %v, want exit 0\n%s", err, out)
	}

	r.git("checkout", "-q", "main")
	r.git("checkout", "-q", "-b", "rename")
	r.write("app/main.tf", "resource \"terraform_data\" \"b\" {\n  input = \"a\"\n}\n")
	r.commit("rename")
	out, err := review(t, r.dir, "--base", "main", "--virtual-plans", "0")
	if exitCode(err) != 0 || !strings.Contains(out, "### ✅ `app`") || !strings.Contains(out, "**⚠️ Would destroy existing objects**") {
		t.Errorf("a destroy without --fail-on-destroy: got %v, want exit 0 and a warning\n%s", err, out)
	}
	out, err = review(t, r.dir, "--base", "main", "--virtual-plans", "0", "--fail-on-destroy")
	if exitCode(err) != 2 || !strings.Contains(out, "### ❌ `app`") || !strings.Contains(out, "`--fail-on-destroy` blocks that") {
		t.Errorf("a destroy with --fail-on-destroy: got %v, want exit 2\n%s", err, out)
	}

	r.git("checkout", "-q", "main")
	r.git("checkout", "-q", "-b", "delete")
	r.git("rm", "-q", "-r", "old")
	r.commit("delete")
	if out, err := review(t, r.dir, "--base", "main", "--virtual-plans", "0"); exitCode(err) != 0 || !strings.Contains(out, "### ⚠️ `old` (deleted)") {
		t.Errorf("a deleted module without --fail-on-destroy: got %v, want exit 0\n%s", err, out)
	}
	if out, err := review(t, r.dir, "--base", "main", "--virtual-plans", "0", "--fail-on-destroy"); exitCode(err) != 2 || !strings.Contains(out, "### ❌ `old` (deleted)") {
		t.Errorf("a deleted module with --fail-on-destroy: got %v, want exit 2\n%s", err, out)
	}

	if _, err := review(t, r.dir, "--base", "nope", "--fail-on-destroy"); exitCode(err) != 1 {
		t.Errorf("an unknown --base: got %v, want exit 1", err)
	}

	// A replacement only a plan shows: terraform_data replaces itself
	// when triggers_replace changes.
	if bin, err := terraform.Detect(context.Background(), "terraform"); err != nil || !atLeast111(bin.Version) {
		t.Skip("virtual plans need terraform 1.11 or later")
	}
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not installed")
	}
	r.git("checkout", "-q", "main")
	r.git("checkout", "-q", "-b", "replace")
	r.write("app/main.tf", "resource \"terraform_data\" \"a\" {\n  input            = \"a\"\n  triggers_replace = \"2\"\n}\n")
	r.commit("replace")
	out, err = review(t, r.dir, "--base", "main")
	if exitCode(err) != 0 || !strings.Contains(out, "♻️ replace `terraform_data.a`") {
		t.Errorf("a replacement without --fail-on-destroy: got %v, want exit 0\n%s", err, out)
	}
	out, err = review(t, r.dir, "--base", "main", "--fail-on-destroy")
	if exitCode(err) != 2 || !strings.Contains(out, "`--fail-on-destroy` blocks that") {
		t.Errorf("a replacement with --fail-on-destroy: got %v, want exit 2\n%s", err, out)
	}
}
