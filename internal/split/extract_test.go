package split

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

const extractMain = `terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

variable "env" {
  type = string
}

locals {
  prefix = "shop-${var.env}"
  tags   = { Env = var.env }
}

data "aws_availability_zones" "az" {}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
  tags       = local.tags
}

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

resource "aws_instance" "app" {
  ami                    = "ami-123"
  instance_type          = "t3.micro"
  subnet_id              = aws_subnet.private[0].id
  vpc_security_group_ids = [aws_security_group.web.id]
  depends_on             = [aws_subnet.private, aws_security_group.web]
}

output "subnet_ids" {
  value = aws_subnet.private[*].id
}
`

func extractFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(extractMain), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func parses(t *testing.T, name string, src []byte) {
	t.Helper()
	if _, diags := hclsyntax.ParseConfig(src, name, hcl.InitialPos); diags.HasErrors() {
		t.Fatalf("%s does not parse: %s\n%s", name, diags.Error(), src)
	}
}

func TestExtractModule(t *testing.T) {
	dir := extractFixture(t)
	x, err := Extract(ExtractOptions{Dir: dir, Move: []string{"aws_vpc.main", "aws_subnet.private"}, To: filepath.Join(dir, "modules", "network")})
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Problems) > 0 {
		t.Fatalf("problems: %v", x.Problems)
	}
	if x.Name != "network" || strings.Join(x.Moved, ",") != "aws_subnet.private,aws_vpc.main" || strings.Join(x.Along, ",") != "data.aws_availability_zones.az" {
		t.Fatalf("name %s, moved %v, along %v", x.Name, x.Moved, x.Along)
	}
	if len(x.Inputs) != 1 || x.Inputs[0] != (Pass{Name: "tags", Value: "local.tags"}) {
		t.Errorf("inputs: %+v", x.Inputs)
	}
	wantOut := []Pass{{Name: "aws_subnet_private_id", Value: "aws_subnet.private[*].id"}, {Name: "aws_vpc_main_id", Value: "aws_vpc.main.id"}}
	if len(x.Outputs) != 2 || x.Outputs[0] != wantOut[0] || x.Outputs[1] != wantOut[1] {
		t.Errorf("outputs: %+v", x.Outputs)
	}
	for path, data := range x.Files {
		if data != nil {
			parses(t, path, data)
		}
	}
	mod := string(x.Files[filepath.Join(dir, "modules", "network", "main.tf")])
	for _, want := range []string{`source  = "hashicorp/aws"`, `resource "aws_vpc" "main"`, `tags       = var.tags`, `data "aws_availability_zones" "az" {}`, `vpc_id            = aws_vpc.main.id`} {
		if !strings.Contains(mod, want) {
			t.Errorf("module main.tf lacks %q:\n%s", want, mod)
		}
	}
	root := string(x.Files[filepath.Join(dir, "main.tf")])
	for _, want := range []string{
		`vpc_id = module.network.aws_vpc_main_id`,
		`subnet_id              = module.network.aws_subnet_private_id[0]`,
		`depends_on             = [module.network, aws_security_group.web]`,
		`value = module.network.aws_subnet_private_id`,
		`tags   = local.tags`,
	} {
		if !strings.Contains(root, want) {
			t.Errorf("main.tf lacks %q:\n%s", want, root)
		}
	}
	for _, gone := range []string{`resource "aws_vpc" "main"`, `data "aws_availability_zones"`} {
		if strings.Contains(root, gone) {
			t.Errorf("main.tf still has %s", gone)
		}
	}
	call := string(x.Files[filepath.Join(dir, "network.tf")])
	for _, want := range []string{`source = "./modules/network"`, `tags = local.tags`, "from = aws_vpc.main", "to   = module.network.aws_vpc.main", "to   = module.network.aws_subnet.private"} {
		if !strings.Contains(call, want) {
			t.Errorf("network.tf lacks %q:\n%s", want, call)
		}
	}
}

func TestExtractRefusesWhatCannotCross(t *testing.T) {
	dir := extractFixture(t)
	src := strings.Replace(extractMain, `resource "aws_instance" "app" {`, "resource \"aws_instance\" \"app\" {\n  lifecycle {\n    replace_triggered_by = [aws_vpc.main]\n  }\n", 1)
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	x, err := Extract(ExtractOptions{Dir: dir, Move: []string{"aws_vpc.main", "aws_subnet.private"}, To: filepath.Join(dir, "modules", "network")})
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Problems) != 1 || !strings.Contains(x.Problems[0], "replace_triggered_by") {
		t.Fatalf("problems: %v", x.Problems)
	}
	if _, err := Extract(ExtractOptions{Dir: dir, Move: []string{"aws_vpc.main"}, To: dir}); err == nil {
		t.Error("extracting into the module's own directory was accepted")
	}
}

func TestExtractPassesAliasesImportsAndPaths(t *testing.T) {
	dir := t.TempDir()
	src := `terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

provider "aws" {
  alias  = "west"
  region = "us-west-2"
}

resource "aws_s3_bucket" "replica" {
  provider = aws.west
  bucket   = "replica"
}

resource "aws_s3_bucket_policy" "replica" {
  provider = aws.west
  bucket   = aws_s3_bucket.replica.id
  policy   = file("${path.module}/policy.json")
}

import {
  to = aws_s3_bucket.replica
  id = "replica"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	x, err := Extract(ExtractOptions{Dir: dir, Move: []string{"aws_s3_bucket.replica", "aws_s3_bucket_policy.replica"}, To: filepath.Join(dir, "modules", "replica")})
	if err != nil || len(x.Problems) > 0 {
		t.Fatalf("err %v, problems %v", err, x.Problems)
	}
	mod := string(x.Files[filepath.Join(dir, "modules", "replica", "main.tf")])
	for _, want := range []string{"configuration_aliases = [aws.west]", `file("${path.root}/policy.json")`, "provider = aws.west"} {
		if !strings.Contains(mod, want) {
			t.Errorf("module lacks %q:\n%s", want, mod)
		}
	}
	call := string(x.Files[filepath.Join(dir, "replica.tf")])
	if !strings.Contains(call, "aws.west = aws.west") {
		t.Errorf("the call does not pass the alias:\n%s", call)
	}
	root := string(x.Files[filepath.Join(dir, "main.tf")])
	if !strings.Contains(root, "to = module.replica.aws_s3_bucket.replica") {
		t.Errorf("the import does not target the module:\n%s", root)
	}
	if len(x.Notes) == 0 || !strings.Contains(strings.Join(x.Notes, " "), "path.module") {
		t.Errorf("no note about path.module: %v", x.Notes)
	}
	for path, data := range x.Files {
		if data != nil {
			parses(t, path, data)
		}
	}
}
