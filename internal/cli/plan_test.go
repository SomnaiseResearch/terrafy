package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPlanExclude plans terraform_data with an exclusion: what depends on
// the excluded resource is left out too, and both are named.
func TestPlanExclude(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not installed")
	}
	dir := t.TempDir()
	src := "resource \"terraform_data\" \"a\" {\n  input = \"a\"\n}\nresource \"terraform_data\" \"b\" {\n  input = terraform_data.a.output\n}\nresource \"terraform_data\" \"c\" {\n  input = \"c\"\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	stderr := captureStderr(t, func() {
		out, err := runCmd(t, newRoot(), "plan", dir, "--exclude", "terraform_data.a", "--json")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(out, `"create": 1`) {
			t.Errorf("only c is planned:\n%s", out)
		}
	})
	if !strings.Contains(stderr, "Planned 1 of 3 resources with -target. Excluded: terraform_data.a. Also left out because they depend on an excluded resource: terraform_data.b.") {
		t.Errorf("stderr:\n%s", stderr)
	}
	if _, err := runCmd(t, newRoot(), "plan", dir, "--exclude", "aws_instance.nope"); err == nil || !strings.Contains(err.Error(), "matches no resource") {
		t.Errorf("an exclusion that matches nothing: %v", err)
	}
}

// captureStderr returns what f writes to the process's stderr.
func captureStderr(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		done <- b.String()
	}()
	f()
	os.Stderr = old
	w.Close()
	return <-done
}
