package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestPinToolCheck reports a pinned commit as pinned, refuses a
// directory outside the project and names a damaged lock file, without
// network access.
func TestPinToolCheck(t *testing.T) {
	root := t.TempDir()
	src := "provider \"aws\" {\n  region = \"eu-central-1\"\n}\n\nmodule \"app\" {\n  source = \"git::https://example.com/mods.git?ref=0123456789abcdef0123456789abcdef01234567\"\n}\n"
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Root: root}
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := PinTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"check":true}`))
	if res.IsError || !strings.Contains(res.Content, "Everything is pinned: 1 module source") {
		t.Fatalf("%+v", res)
	}
	res = PinTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"dir":"/"}`))
	if !res.IsError {
		t.Fatalf("outside the project: %+v", res)
	}
	// A lock file with a number among its hashes is named, not fine.
	lock := "provider \"registry.terraform.io/hashicorp/aws\" {\n  version = \"6.0.0\"\n  hashes = [\n    \"h1:aaaa\",\n    42,\n  ]\n}\n"
	if err := os.WriteFile(filepath.Join(root, ".terraform.lock.hcl"), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	e = NewEngine(root, t.TempDir(), config.Defaults(), nil)
	for _, input := range []string{`{"check":true}`, `{}`} {
		res = PinTool{E: e}.Run(context.Background(), env, json.RawMessage(input))
		if res.IsError || strings.Contains(res.Content, "Everything is pinned") ||
			!strings.Contains(res.Content, `.terraform.lock.hcl cannot be checked, and terraform init rejects it too: line 5: a hash is a number, not a string (provider "hashicorp/aws")`) {
			t.Fatalf("%s: %+v", input, res)
		}
	}
}

// TestStateSecretsOp lists the secrets of a local state without
// terraform and without any value.
func TestStateSecretsOp(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("resource \"random_password\" \"db\" {\n  length = 16\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := `{"version": 4, "terraform_version": "1.13.1", "serial": 1, "lineage": "x", "outputs": {},
"resources": [{"mode": "managed", "type": "random_password", "name": "db", "provider": "provider[\"registry.terraform.io/hashicorp/random\"]",
"instances": [{"attributes": {"result": "hunter2"}, "sensitive_attributes": [[{"type": "get_attr", "value": "result"}]]}]}]}`
	if err := os.WriteFile(filepath.Join(root, "terraform.tfstate"), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := StateTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"op":"secrets"}`))
	if res.IsError || !strings.Contains(res.Content, "random_password.db result") || strings.Contains(res.Content, "hunter2") {
		t.Fatalf("%+v", res)
	}
}

// TestPinCompletesLockFiles runs terraform providers lock for a lock
// file with checksums of one platform; it downloads the null provider
// for four platforms: TERRAFY_LOCK_IT=1.
func TestPinCompletesLockFiles(t *testing.T) {
	if os.Getenv("TERRAFY_LOCK_IT") == "" {
		t.Skip("set TERRAFY_LOCK_IT=1 to download provider packages")
	}
	bin, err := terraform.Detect(context.Background(), "terraform")
	if err != nil {
		t.Skip("terraform not installed")
	}
	root := t.TempDir()
	src := "terraform {\n  required_providers {\n    null = {\n      source  = \"hashicorp/null\"\n      version = \"3.2.4\"\n    }\n  }\n}\n\nresource \"null_resource\" \"x\" {}\n"
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), bin)
	if out, err := e.Runner.Init(context.Background(), root, false, false, nil); err != nil || out.ExitCode != 0 {
		t.Fatalf("init: %v", err)
	}
	// Keep only this platform's h1 checksum, as a lock file written
	// through a plugin cache or a mirror has it.
	lock := filepath.Join(root, ".terraform.lock.hcl")
	data, _ := os.ReadFile(lock)
	var kept []string
	h1 := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "\"zh:") || (strings.HasPrefix(trimmed, "\"h1:") && h1) {
			continue
		}
		if strings.HasPrefix(trimmed, "\"h1:") {
			h1 = true
		}
		kept = append(kept, line)
	}
	if err := os.WriteFile(lock, []byte(strings.Join(kept, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := PinTool{E: e}.Run(context.Background(), env, json.RawMessage(`{}`))
	if res.IsError || !strings.Contains(res.Content, "added the checksums of linux_amd64") {
		t.Fatalf("%+v", res)
	}
	data, _ = os.ReadFile(lock)
	if n := strings.Count(string(data), "\"h1:"); n < 4 {
		t.Fatalf("%d h1 checksums:\n%s", n, data)
	}
}
