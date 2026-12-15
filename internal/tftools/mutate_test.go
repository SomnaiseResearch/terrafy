package tftools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestFileMutants: CIDRs opened to the internet come first, then security
// booleans, then validations, then other booleans; every mutant changes
// exactly what it says.
func TestFileMutants(t *testing.T) {
	src := []byte(`variable "env" {
  type = string
  validation {
    condition     = contains(["dev", "prod"], var.env)
    error_message = "dev or prod"
  }
}

resource "aws_db_instance" "db" {
  storage_encrypted   = true
  deletion_protection = true
  apply_immediately   = false
}

resource "aws_security_group" "app" {
  ingress {
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["10.0.0.0/16"]
  }
}
`)
	ms := fileMutants("main.tf", src)
	var whats []string
	for _, m := range ms {
		whats = append(whats, m.What)
	}
	want := []string{
		"aws_security_group.app ingress: cidr_blocks opened to 0.0.0.0/0",
		"aws_db_instance.db: deletion_protection = false (was true)",
		"aws_db_instance.db: storage_encrypted = false (was true)",
		"variable env: validation removed",
		"aws_db_instance.db: apply_immediately = true (was false)",
	}
	m := &terraform.Module{Files: []string{"main.tf"}}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	var ordered []string
	for _, mu := range mutantsOf(dir, m, 10) {
		ordered = append(ordered, mu.What)
	}
	if strings.Join(ordered, "\n") != strings.Join(want, "\n") {
		t.Fatalf("mutants:\n%s\nwant:\n%s", strings.Join(ordered, "\n"), strings.Join(want, "\n"))
	}
	for _, mu := range ms {
		s := string(mu.Src)
		switch {
		case strings.Contains(mu.What, "cidr_blocks"):
			if !strings.Contains(s, `"0.0.0.0/0"`) || strings.Contains(s, "10.0.0.0/16") {
				t.Errorf("cidr mutant:\n%s", s)
			}
		case strings.Contains(mu.What, "validation removed"):
			if strings.Contains(s, "validation") || !strings.Contains(s, "storage_encrypted") {
				t.Errorf("validation mutant:\n%s", s)
			}
		case strings.Contains(mu.What, "storage_encrypted"):
			if !strings.Contains(s, "storage_encrypted   = false") || !strings.Contains(s, "deletion_protection = true") {
				t.Errorf("flip mutant:\n%s", s)
			}
		}
	}
	if len(mutantsOf(dir, m, 2)) != 2 {
		t.Error("max is not kept")
	}
}

// TestMutationScoreLive runs the tool on a module whose test checks only
// one of random_password's booleans: that flip is caught, the others
// survive. Set TERRAFY_MUTATE_IT to run it; it downloads the random
// provider.
func TestMutationScoreLive(t *testing.T) {
	if os.Getenv("TERRAFY_MUTATE_IT") == "" {
		t.Skip("set TERRAFY_MUTATE_IT to run terraform test on mutants")
	}
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform is not installed")
	}
	root := t.TempDir()
	files := map[string]string{
		"main.tf": `terraform {
  required_providers {
    random = { source = "hashicorp/random", version = "~> 3.7" }
  }
}

resource "random_password" "db" {
  length  = 24
  special = true
  upper   = true
}
`,
		"tests/password.tftest.hcl": `mock_provider "random" {}

run "special_characters" {
  command = plan
  assert {
    condition     = random_password.db.special == true
    error_message = "the password must use special characters"
  }
}
`,
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin, err := terraform.Detect(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Root: root, Runner: &terraform.Runner{Bin: bin, PluginCacheDir: os.Getenv("TF_PLUGIN_CACHE_DIR")}}
	env := &tools.Env{Root: root, WorkDir: root, Files: tools.NewFileTracker(), Checkpoints: tools.NewCheckpoints(), OutputLimit: 1 << 20}
	raw, _ := json.Marshal(map[string]any{})
	res := MutateTool{E: e}.Run(context.Background(), env, raw)
	t.Log(res.Content)
	if res.IsError || !strings.Contains(res.Content, "Mutation score 1/2") ||
		!strings.Contains(res.Content, "random_password.db: upper = false (was true)") {
		t.Fatalf("result: %s", res.Content)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 2 {
		t.Errorf("the module directory changed: %v", entries)
	}
}
