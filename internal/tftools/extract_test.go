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

const extractProject = `terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

provider "aws" {
  region = "eu-central-1"
}

variable "env" {
  type    = string
  default = "prod"
}

locals {
  prefix = "shop-${var.env}"
  tags   = { Env = var.env }
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
  tags       = local.tags
}

data "aws_availability_zones" "az" {}

resource "aws_subnet" "private" {
  count             = 2
  vpc_id            = aws_vpc.main.id
  cidr_block        = cidrsubnet(aws_vpc.main.cidr_block, 8, count.index)
  availability_zone = data.aws_availability_zones.az.names[count.index]
  tags              = local.tags
}

resource "aws_security_group" "web" {
  name   = "${local.prefix}-web"
  vpc_id = aws_vpc.main.id
  tags   = local.tags
}

output "subnet_ids" {
  value = aws_subnet.private[*].id
}
`

// TestExtractModuleIsProven extracts the network of a root module and
// proves with a virtual plan that only moves happen. It needs terraform
// 1.11+ and the AWS provider: TERRAFY_OFFLINE_PLAN_TEST=1 (TERRAFY_HOME
// selects the plugin cache).
func TestExtractModuleIsProven(t *testing.T) {
	if os.Getenv("TERRAFY_OFFLINE_PLAN_TEST") == "" {
		t.Skip("set TERRAFY_OFFLINE_PLAN_TEST=1 (downloads the AWS provider unless it is cached)")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(extractProject), 0o644); err != nil {
		t.Fatal(err)
	}
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		home = t.TempDir()
	}
	cfg := config.Defaults()
	cfg.Terraform.PluginCacheDir = filepath.Join(home, "cache", "plugins")
	bin, err := terraform.Detect(context.Background(), "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	e := NewEngine(root, home, cfg, bin)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20, Checkpoints: tools.NewCheckpoints()}
	res := ExtractTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"move":["aws_vpc.main","aws_subnet.private"],"to":"modules/network"}`))
	if res.IsError || !strings.Contains(res.Content, "Proven: a virtual plan against the module as it is shows only moves") {
		t.Fatalf("not proven:\n%s", res.Content)
	}
	if _, err := os.Stat(filepath.Join(root, "modules", "network", "main.tf")); !os.IsNotExist(err) {
		t.Fatal("a preview wrote files")
	}
	res = ExtractTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"move":["aws_vpc.main","aws_subnet.private"],"to":"modules/network","write":true}`))
	if res.IsError || !strings.Contains(res.Content, "Wrote 5 files") {
		t.Fatalf("write:\n%s", res.Content)
	}
	t.Log(res.Content)
}
