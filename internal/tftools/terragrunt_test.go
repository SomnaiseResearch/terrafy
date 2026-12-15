package tftools

import (
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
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

func TestRemoteRunNote(t *testing.T) {
	ws := &terraform.Workspace{Modules: []*terraform.Module{
		{Rel: "envs/prod", Backend: "cloud"},
		{Rel: "envs/dev", Backend: "s3"},
	}}
	note := remoteRunNote(ws)
	if !strings.Contains(note, "HCP Terraform: envs/prod run in HCP Terraform") || strings.Contains(note, "envs/dev") {
		t.Fatalf("note: %s", note)
	}
	if remoteRunNote(&terraform.Workspace{}) != "" {
		t.Error("note without remote runs")
	}
}
