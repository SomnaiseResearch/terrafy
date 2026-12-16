package gui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
)

func testSession(t *testing.T, dir string) *Session {
	t.Helper()
	t.Setenv(brand.EnvVar("HOME"), t.TempDir())
	s, err := Start(context.Background(), app.Options{Cwd: dir, Model: "mock/scripted", Trust: true, Target: "none"}, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// TestFilesStayInTheProject: the Files tab reads the project and nothing
// else, neither through .. nor through a symlink, and no state file.
func TestFilesStayInTheProject(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("no"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("terraform {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	s := testSession(t, dir)
	if st, body := s.Call("GET", "/api/file?path=main.tf", nil); st != 200 || !strings.Contains(string(body), "terraform {}") {
		t.Fatalf("main.tf: %d %s", st, body)
	}
	for _, p := range []string{"../" + filepath.Base(outside) + "/secret.txt", "link.txt", "terraform.tfstate", "/etc/hosts"} {
		if st, body := s.Call("GET", "/api/file?path="+p, nil); st == 200 {
			t.Errorf("%s was read: %s", p, body)
		}
	}
	st, body := s.Call("GET", "/api/files?dir=", nil)
	if st != 200 || strings.Contains(string(body), "tfstate") || !strings.Contains(string(body), "main.tf") {
		t.Errorf("listing: %d %s", st, body)
	}
	if st, _ := s.Call("GET", "/api/files?dir=..", nil); st == 200 {
		t.Error("the parent folder was listed")
	}
}

// TestGitStagesOnlyWhatGitLists: staging and diffs take only paths git
// status names; the commit message goes on stdin.
func TestGitStagesOnlyWhatGitLists(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "T", "GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "T", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("terraform {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := testSession(t, dir)
	if st, body := s.Call("POST", "/api/git/stage", []byte(`{"paths":["--force","../x"]}`)); st != 400 {
		t.Errorf("unlisted paths were staged: %d %s", st, body)
	}
	if st, body := s.Call("POST", "/api/git/stage", []byte(`{"paths":["main.tf"]}`)); st != 204 {
		t.Fatalf("stage: %d %s", st, body)
	}
	if st, body := s.Call("POST", "/api/git/commit", []byte(`{"message":"--amend\n\nfirst"}`)); st != 200 {
		t.Fatalf("commit: %d %s", st, body)
	}
	out, _ := exec.Command("git", "-C", dir, "log", "--format=%s").CombinedOutput()
	if strings.TrimSpace(string(out)) != "--amend" {
		t.Errorf("the message was not taken as text: %q", out)
	}
}
