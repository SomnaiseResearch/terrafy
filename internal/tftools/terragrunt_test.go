package tftools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerragruntNote(t *testing.T) {
	root := t.TempDir()
	if terragruntNote(root) != "" {
		t.Fatal("note without terragrunt files")
	}
	for _, p := range []string{"live/prod/app/terragrunt.hcl", "live/dev/app/terragrunt.hcl", ".terragrunt-cache/x/terragrunt.hcl"} {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("terraform {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	note := terragruntNote(root)
	if !strings.Contains(note, "Terragrunt: 2 file(s) (live/dev/app/terragrunt.hcl, live/prod/app/terragrunt.hcl). tf_plan and tf_validate") {
		t.Fatalf("note: %s", note)
	}
}
