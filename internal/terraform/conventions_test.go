package terraform

import (
	"path/filepath"
	"strings"
	"testing"
)

func conventionsProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	envMain := func(env string) string {
		return `terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
  backend "s3" {
    bucket       = "acme-tfstate"
    key          = "envs/` + env + `/terraform.tfstate"
    use_lockfile = true
  }
}

locals {
  name_prefix = "shop-` + env + `"
  tags        = { Environment = "` + env + `", Owner = "platform", Project = "shop" }
}

module "network" {
  source = "../../modules/network"
  tags   = local.tags
}

module "vpc_endpoints" {
  source  = "terraform-aws-modules/vpc/aws//modules/vpc-endpoints"
  version = "5.21.0"
}

resource "aws_s3_bucket" "logs" {
  bucket = "${local.name_prefix}-logs"
  tags   = merge(local.tags, { Name = "logs" })
}

resource "aws_sqs_queue" "jobs" {
  name              = "${local.name_prefix}-jobs"
  kms_master_key_id = "alias/shop"
  tags              = local.tags
}
`
	}
	writeEnvFiles(t, root, map[string]string{
		"envs/prod/main.tf":  envMain("prod"),
		"envs/stage/main.tf": envMain("stage"),
		"modules/network/versions.tf": `terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}
`,
		"modules/network/variables.tf": "variable \"tags\" {\n  type        = map(string)\n  description = \"Tags for every object\"\n}\n",
		"modules/network/outputs.tf":   "output \"vpc_id\" {\n  value = aws_vpc.this.id\n}\n",
		"modules/network/main.tf": `resource "aws_vpc" "this" {
  cidr_block = "10.0.0.0/16"
  tags       = var.tags
}

resource "aws_flow_log" "this" {
  vpc_id     = aws_vpc.this.id
  kms_key_id = "alias/shop"
}

resource "aws_cloudwatch_log_group" "flow" {
  name       = "legacy-flow-logs"
  kms_key_id = "alias/shop"
  tags       = { Name = "flow" }
}
`,
	})
	return root
}

func TestLearnConventions(t *testing.T) {
	ws, err := Scan(conventionsProject(t))
	if err != nil {
		t.Fatal(err)
	}
	c := LearnConventions(ws)
	text := strings.Join(c.Lines, "\n")
	for _, want := range []string{
		"Tags: 4 of 5 tagged resources carry Environment, Owner, Project (from local.tags, merged with what is specific).",
		`Names: 4 of 5 named resources start with "${local.name_prefix}-".`,
		"Child modules call their main resource of a type \"this\" (or \"main\").",
		"Provider versions are pinned with ~> (3 of 3 constraints).",
		"State: the s3 backend in 2 root module(s), keys such as envs/prod/terraform.tfstate, envs/stage/terraform.tfstate, locking with use_lockfile.",
		"Shared local modules: modules/network (2 callers)",
		"Encryption uses customer managed KMS keys (4 resources set one)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestNewResourceNotes(t *testing.T) {
	root := conventionsProject(t)
	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	c := LearnConventions(ws)
	writeEnvFiles(t, root, map[string]string{"envs/prod/extra.tf": `resource "aws_s3_bucket" "exports" {
  bucket = "exports-bucket"
  tags   = { Name = "exports" }
}

resource "aws_s3_bucket" "archive" {
  bucket = "${local.name_prefix}-archive"
  tags   = local.tags
}
`})
	m, err := ScanModule(filepath.Join(root, "envs/prod"))
	if err != nil {
		t.Fatal(err)
	}
	old := map[string]bool{"aws_s3_bucket.logs": true, "aws_sqs_queue.jobs": true}
	notes := strings.Join(c.NewResourceNotes(m, old), "\n")
	for _, want := range []string{
		"aws_s3_bucket.exports has no tag Environment, Owner, Project, which 4 of 5 tagged resources here carry",
		`aws_s3_bucket.exports is named "exports-bucket"; 4 of 5 names here start with "${local.name_prefix}-"`,
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("missing %q in:\n%s", want, notes)
		}
	}
	if strings.Contains(notes, "archive") || strings.Contains(notes, "logs") {
		t.Errorf("a resource that follows the conventions, or an old one, is noted:\n%s", notes)
	}
}
