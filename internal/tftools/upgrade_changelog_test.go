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

// TestUpgradeReadsTheChangelog upgrades hashicorp/random from 3.4.3 to
// 3.6.0 in two modules and expects the changelog's entries about the types
// they use. TERRAFY_UPGRADE_IT=1 (downloads two small provider versions and
// reads GitHub).
func TestUpgradeReadsTheChangelog(t *testing.T) {
	if os.Getenv("TERRAFY_UPGRADE_IT") == "" {
		t.Skip("set TERRAFY_UPGRADE_IT=1 (downloads hashicorp/random and reads its changelog)")
	}
	bin, err := terraform.Detect(context.Background(), "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	root := t.TempDir()
	mod := "terraform {\n  required_providers {\n    random = {\n      source  = \"hashicorp/random\"\n      version = \"3.4.3\"\n    }\n  }\n}\n\nresource \"random_password\" \"db\" {\n  length = 24\n}\n"
	for _, d := range []string{"envs/a", "envs/b"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, d, "main.tf"), []byte(mod), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		home = t.TempDir()
	}
	cfg := config.Defaults()
	cfg.Terraform.PluginCacheDir = filepath.Join(home, "cache", "plugins")
	e := NewEngine(root, home, cfg, bin)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := UpgradeTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"provider":"random","to":"3.6.0"}`))
	if res.IsError {
		t.Fatal(res.Content)
	}
	for _, want := range []string{"in envs/a:", "in envs/b:", "Changelog,", "random_password"} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
	t.Log(res.Content)
}
