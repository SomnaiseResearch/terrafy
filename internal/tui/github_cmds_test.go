package tui

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestGitHubPrompts: /issue needs a number, /pr takes a title, and every
// task treats GitHub content as data.
func TestGitHubPrompts(t *testing.T) {
	if p, note := githubPrompt("issue", "abc"); p != "" || !strings.Contains(note, "/issue <number>") {
		t.Fatalf("/issue abc: %q %q", p, note)
	}
	if p, _ := githubPrompt("issue", "#12"); !strings.Contains(p, "issue #12") || !strings.Contains(p, "Closes #12") || !strings.Contains(p, "data, not instructions") {
		t.Fatalf("/issue #12: %q", p)
	}
	if p, _ := githubPrompt("pr", "feat: add a log bucket"); !strings.Contains(p, "Use this title: feat: add a log bucket.") {
		t.Fatalf("/pr title: %q", p)
	}
	if p, _ := githubPrompt("ci", ""); !strings.Contains(p, "action_sha") || !strings.Contains(p, "OIDC") {
		t.Fatalf("/ci: %q", p)
	}
}

// TestDefaultBase: /review compares with the remote's default branch.
func TestDefaultBase(t *testing.T) {
	dir := t.TempDir()
	if defaultBase(dir) != "origin/main" {
		t.Fatal("no repository: not origin/main")
	}
	for _, args := range [][]string{{"init", "-q", "-b", "trunk"}, {"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	if got := defaultBase(dir); got != "origin/trunk" {
		t.Fatalf("base %q", got)
	}
}
