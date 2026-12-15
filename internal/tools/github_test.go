//go:build !windows

package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// ghRepo makes a work tree on main with a pushed first commit and a bare
// remote, like a clone of a GitHub repository.
func ghRepo(t *testing.T) (root, remote string) {
	dir := t.TempDir()
	remote = filepath.Join(dir, "remote.git")
	gitRun(t, dir, "git", "init", "-q", "--bare", "-b", "main", remote)
	root = filepath.Join(dir, "work")
	gitRun(t, dir, "git", "init", "-q", "-b", "main", root)
	for _, kv := range [][2]string{{"user.email", "test@example.com"}, {"user.name", "Test"}, {"commit.gpgsign", "false"}} {
		gitRun(t, root, "git", "config", kv[0], kv[1])
	}
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("# start\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "git", "add", "main.tf")
	gitRun(t, root, "git", "commit", "-q", "-m", "init")
	gitRun(t, root, "git", "remote", "add", "origin", remote)
	gitRun(t, root, "git", "push", "-q", "-u", "origin", "main")
	return root, remote
}

// fakeGH puts a gh on the PATH that logs its arguments and stdin and
// answers like GitHub would.
func fakeGH(t *testing.T, script string) (calls, stdin string) {
	bin := t.TempDir()
	calls, stdin = filepath.Join(bin, "calls.log"), filepath.Join(bin, "stdin.txt")
	body := "#!/bin/sh\necho \"$@\" >> " + calls + "\n" + strings.ReplaceAll(script, "STDIN", stdin)
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	return calls, stdin
}

const ghPRScript = `case "$1 $2" in
"repo view") echo main ;;
"pr create") cat > STDIN; echo "https://github.com/o/r/pull/7" ;;
"pr view") echo "no pull requests found" >&2; exit 1 ;;
esac
`

func runGitHub(t *testing.T, env *Env, in map[string]any) *Result {
	data, _ := json.Marshal(in)
	return GitHubTool{}.Run(context.Background(), env, data)
}

// TestPRCreate: from the default branch a pull request goes out on a new
// branch with exactly the named files, pushed without force, the body on
// stdin; a DCO file in the repository signs the commit off.
func TestPRCreate(t *testing.T) {
	root, remote := ghRepo(t)
	calls, stdin := fakeGH(t, ghPRScript)
	if err := os.WriteFile(filepath.Join(root, "DCO"), []byte("Developer Certificate of Origin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "git", "add", "DCO")
	gitRun(t, root, "git", "commit", "-q", "-m", "dco")
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("resource \"terraform_data\" \"x\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "scratch.tf"), []byte("# not part of the change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := &Env{Root: root, WorkDir: root}
	res := runGitHub(t, env, map[string]any{"op": "pr_create", "title": "feat: add a data resource", "body": "What and why.", "files": []string{"main.tf"}})
	if res.IsError || !strings.Contains(res.Content, "https://github.com/o/r/pull/7") {
		t.Fatalf("pr_create: %s", res.Content)
	}
	if b := gitRun(t, root, "git", "rev-parse", "--abbrev-ref", "HEAD"); b != "terrafy/feat-add-a-data-resource" {
		t.Fatalf("branch %s", b)
	}
	if files := gitRun(t, root, "git", "show", "--name-only", "--format=", "HEAD"); files != "main.tf" {
		t.Fatalf("committed %q", files)
	}
	if msg := gitRun(t, root, "git", "log", "-1", "--format=%B"); !strings.Contains(msg, "Signed-off-by: Test <test@example.com>") {
		t.Fatalf("no sign-off: %q", msg)
	}
	if refs := gitRun(t, root, "git", "ls-remote", remote); !strings.Contains(refs, "refs/heads/terrafy/feat-add-a-data-resource") {
		t.Fatalf("not pushed: %s", refs)
	}
	log, _ := os.ReadFile(calls)
	if !strings.Contains(string(log), "pr create --title feat: add a data resource --base main --head terrafy/feat-add-a-data-resource --body-file -") {
		t.Fatalf("gh calls: %s", log)
	}
	if body, _ := os.ReadFile(stdin); string(body) != "What and why." {
		t.Fatalf("body %q", body)
	}
	if st := gitRun(t, root, "git", "status", "--porcelain"); !strings.Contains(st, "scratch.tf") {
		t.Fatalf("an unnamed file was committed: %q", st)
	}
}

// TestPRCreateRefusesProtectedFilesAndAsks: state files are never
// committed, and opening a pull request asks in every mode.
func TestPRCreateRefusesProtectedFilesAndAsks(t *testing.T) {
	root, _ := ghRepo(t)
	fakeGH(t, ghPRScript)
	if err := os.WriteFile(filepath.Join(root, "terraform.tfstate"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := &Env{Root: root, WorkDir: root, Protected: func(abs string) bool { return strings.HasSuffix(abs, ".tfstate") }}
	in := map[string]any{"op": "pr_create", "title": "chore: state", "body": "x", "files": []string{"terraform.tfstate"}}
	data, _ := json.Marshal(in)
	if a, err := (GitHubTool{}).Describe(env, data); err != nil || a.Risk != RiskDangerous {
		t.Fatalf("describe: %v %+v", err, a)
	}
	if res := runGitHub(t, env, in); !res.IsError || !strings.Contains(res.Content, "protected") {
		t.Fatalf("a state file was committed: %s", res.Content)
	}
}

// TestChecksShowFailedLogs: checks lists every check and adds the end of
// the log of each failed run, even though gh exits non-zero then.
func TestChecksShowFailedLogs(t *testing.T) {
	root, _ := ghRepo(t)
	fakeGH(t, `case "$1 $2" in
"pr checks") echo '[{"name":"Build and test","state":"FAILURE","bucket":"fail","link":"https://github.com/o/r/actions/runs/42/job/1","workflow":"CI"},{"name":"CodeQL","state":"SUCCESS","bucket":"pass","link":"https://github.com/o/r/actions/runs/43/job/2","workflow":"CodeQL"}]'; exit 1 ;;
"run view") echo "main.tf:3: unsupported argument \"acl\""; echo "Error: Process completed with exit code 1." ;;
esac
`)
	res := runGitHub(t, &Env{Root: root, WorkDir: root}, map[string]any{"op": "checks", "number": 5})
	if res.IsError {
		t.Fatalf("checks: %s", res.Content)
	}
	for _, want := range []string{"1 passed, 1 failed", "Failed: Build and test", "run 42 (CI)", "unsupported argument \"acl\""} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in %s", want, res.Content)
		}
	}
	if strings.Contains(res.Content, "run 43") {
		t.Error("the log of a passed run was added")
	}
}

// TestActionSHA: an action reference resolves to the commit it points at,
// in the form a workflow pins it; anything else is refused.
func TestActionSHA(t *testing.T) {
	root, _ := ghRepo(t)
	fakeGH(t, `case "$1" in
api) echo 0123456789abcdef0123456789abcdef01234567 ;;
esac
`)
	env := &Env{Root: root, WorkDir: root}
	res := runGitHub(t, env, map[string]any{"op": "action_sha", "uses": "aws-actions/configure-aws-credentials@v5"})
	if res.IsError || !strings.Contains(res.Content, "aws-actions/configure-aws-credentials@0123456789abcdef0123456789abcdef01234567 # v5") {
		t.Fatalf("action_sha: %s", res.Content)
	}
	if res := runGitHub(t, env, map[string]any{"op": "action_sha", "uses": "not a reference; rm -rf /"}); !res.IsError {
		t.Fatalf("a bad reference was looked up: %s", res.Content)
	}
}

// TestGitHubLive reads a real repository: set TERRAFY_GH_IT to the path of
// a clone with gh logged in. It only reads.
func TestGitHubLive(t *testing.T) {
	root := os.Getenv("TERRAFY_GH_IT")
	if root == "" {
		t.Skip("TERRAFY_GH_IT not set")
	}
	env := &Env{Root: root, WorkDir: root}
	if res := runGitHub(t, env, map[string]any{"op": "status"}); res.IsError || !strings.Contains(res.Content, "Repository:") {
		t.Fatalf("status: %s", res.Content)
	}
	res := runGitHub(t, env, map[string]any{"op": "action_sha", "uses": "actions/checkout@v4"})
	if res.IsError || !strings.Contains(res.Content, "actions/checkout@") || !strings.Contains(res.Content, "# v4") {
		t.Fatalf("action_sha: %s", res.Content)
	}
	t.Logf("%s", res.Content)
}
