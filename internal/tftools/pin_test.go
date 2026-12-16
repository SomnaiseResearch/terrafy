package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestPinToolCheck reports a pinned commit as pinned and refuses a
// directory outside the project, without network access.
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
