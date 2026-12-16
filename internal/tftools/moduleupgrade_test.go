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

// TestModuleUpgradeLive compares terraform-aws-modules/vpc 5.21.0 with
// 6.9.0 against a call; it reads the public registry and GitHub:
// TERRAFY_REGISTRY_IT=1.
func TestModuleUpgradeLive(t *testing.T) {
	if os.Getenv("TERRAFY_REGISTRY_IT") == "" {
		t.Skip("set TERRAFY_REGISTRY_IT=1 to read the Terraform registry")
	}
	root := t.TempDir()
	src := `terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
  }
}

module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "5.21.0"

  name            = "lumen"
  cidr            = "10.0.0.0/16"
  azs             = ["eu-central-1a", "eu-central-1b"]
  private_subnets = ["10.0.1.0/24", "10.0.2.0/24"]
}

output "nat_ips" {
  value = module.vpc.nat_public_ips
}
`
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	lock := "provider \"registry.terraform.io/hashicorp/aws\" {\n  version     = \"5.100.0\"\n  constraints = \"~> 5.0\"\n}\n"
	if err := os.WriteFile(filepath.Join(root, ".terraform.lock.hcl"), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := ModuleUpgradeTool{E: e}.Run(context.Background(), env, json.RawMessage(`{}`))
	if res.IsError || !strings.Contains(res.Content, `module "vpc"`) || !strings.Contains(res.Content, "major version(s) behind") {
		t.Fatalf("overview: %+v", res)
	}
	res = ModuleUpgradeTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"module":"vpc","to":"6.9.0"}`))
	if res.IsError || !strings.Contains(res.Content, "from 5.21.0 to 6.9.0") {
		t.Fatalf("compare: %+v", res)
	}
	if !strings.Contains(res.Content, "hashicorp/aws") || !strings.Contains(res.Content, "the lock file has 5.100.0") {
		t.Errorf("the provider requirement is missing:\n%s", res.Content)
	}
	t.Log(res.Content)
}
