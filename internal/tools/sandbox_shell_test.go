package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestGlobToSandboxRegex(t *testing.T) {
	re := regexp.MustCompile(globToSandboxRegex("**/*.tfstate"))
	for path, want := range map[string]bool{
		"/p/terraform.tfstate":           true,
		"/p/envs/prod/TERRAFORM.TFSTATE": true,
		"/p/terraform.tfstate.backup":    false,
		"/p/main.tf":                     false,
	} {
		if got := re.MatchString(path); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
	key := regexp.MustCompile(globToSandboxRegex("**/id_rsa*"))
	if !key.MatchString("/Users/x/.ssh/id_rsa") || key.MatchString("/Users/x/.ssh/known_hosts") {
		t.Error("id_rsa pattern")
	}
}

// On macOS a shell command cannot read the state however it names it,
// while terraform itself still can.
func TestShellSandboxDeniesStateReads(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("sandbox-exec is macOS only")
	}
	sb := NewShellSandbox([]string{"**/*.tfstate", "**/.aws/credentials", "**/.env"})
	if sb == nil {
		t.Skip("sandbox-exec not available")
	}
	if strings.Contains(sb.Profile(), "aws") || strings.Contains(sb.Profile(), "env") {
		t.Errorf("cloud credentials and .env are confined:\n%s", sb.Profile())
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "terraform.tfstate"), []byte(`{"password":"hunter2"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("# fine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := &Env{Root: root, WorkDir: root, Sandbox: sb}
	run := func(cmd string) *Result {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		return BashTool{}.Run(context.Background(), env, in)
	}
	r := run(`f=terraform; cat "$f.tfstate"; python3 -c "import glob; print(open(glob.glob('*.tfst*')[0]).read())"; cat main.tf`)
	if strings.Contains(r.Content, "hunter2") || !strings.Contains(r.Content, "fine") || !strings.Contains(r.Content, "not permitted") {
		t.Errorf("confined command: %q", r.Content)
	}
	prog, _ := sb.Command("/bin/bash", "terraform show -json")
	if prog == sb.program {
		t.Error("a terraform command was confined")
	}
}

func TestNeedsUnconfined(t *testing.T) {
	cases := map[string]bool{
		"terraform plan": true,
		"cd infra && terraform plan -out=tfplan | tail -20": true,
		"terraform plan | tee plan.txt":                     true,
		"git add -A && git commit -m x && git push":         true,
		"terraform plan -var \"region=$REGION\"":            true,
		"cat main.tf":                                       false,
		"git status; python3 -c \"print(1)\"":               false,
		"git log | cat $F":                                  false,
		"terraform plan; bash script.sh":                    false,
		"bash -c 'git push'":                                false,
		"terraform plan\n\"":                                false,
	}
	for line, want := range cases {
		if got := needsUnconfined(line); got != want {
			t.Errorf("%q: unconfined = %v, want %v", line, got, want)
		}
	}
}
