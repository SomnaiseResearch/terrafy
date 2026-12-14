package scan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProvidersAndCachedVersions(t *testing.T) {
	dir := t.TempDir()
	src := "resource \"aws_instance\" \"a\" {}\ndata \"google_project\" \"p\" {}\nresource \"random_id\" \"r\" {}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(providersIn(dir), ","); got != "aws,google" {
		t.Fatalf("providers: %s", got)
	}
	cache := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cache, "tflint"), 0o755); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"at": time.Now(), "versions": map[string]string{"aws": "9.9.9"}})
	if err := os.WriteFile(filepath.Join(cache, "tflint", "versions.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	v := rulesetVersions(context.Background(), cache, []string{"aws", "google"})
	if v["aws"] != "9.9.9" || v["google"] != fallbackRulesetVersion["google"] {
		t.Fatalf("versions: %v", v)
	}
}

func TestOwnTFLintConfigWins(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	mod := filepath.Join(root, "modules", "net")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	if hasOwnTFLintConfig(mod) {
		t.Fatal("found a config that does not exist")
	}
	if err := os.WriteFile(filepath.Join(root, ".tflint.hcl"), []byte("config {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !hasOwnTFLintConfig(mod) {
		t.Fatal("the repository config was not found")
	}
}
