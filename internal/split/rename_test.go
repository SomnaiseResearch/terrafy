package split

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func renameProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"modules/net/main.tf": `variable "region" {
  type = string
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
  tags       = { Region = var.region }
}

output "vpc_id" {
  value = aws_vpc.main.id
}
`,
		"envs/prod/main.tf": `variable "region" {
  type = string
}

locals {
  tags = { Env = "prod" }
}

module "net" {
  source = "../../modules/net"
  region = var.region
}

resource "aws_s3_bucket" "logs" {
  bucket = "logs-${var.region}"
  tags   = local.tags
}

resource "aws_s3_bucket_versioning" "logs" {
  bucket = aws_s3_bucket.logs.id
  versioning_configuration {
    status = "Enabled"
  }
}

moved {
  from = aws_s3_bucket.old_logs
  to   = aws_s3_bucket.logs
}

import {
  to = aws_s3_bucket.logs
  id = "logs-eu"
}

output "bucket" {
  value = "${aws_s3_bucket.logs.bucket} in ${module.net.vpc_id}"
}

output "vpc_id" {
  value = module.net.vpc_id
}
`,
		"envs/prod/terraform.tfvars": "region = \"eu-central-1\"\n",
		"envs/app/main.tf": `data "terraform_remote_state" "prod" {
  backend = "local"
  config = {
    path = "../prod/terraform.tfstate"
  }
}

resource "aws_security_group" "app" {
  vpc_id = data.terraform_remote_state.prod.outputs.vpc_id
}
`,
	}
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func renameIn(t *testing.T, root, dir, from, to string) (*Renaming, map[string]string) {
	t.Helper()
	ws, err := terraform.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Rename(RenameOptions{Dir: filepath.Join(root, dir), From: from, To: to, Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for p, data := range r.Files {
		rel, _ := filepath.Rel(root, p)
		files[filepath.ToSlash(rel)] = string(data)
		parses(t, rel, data)
	}
	return r, files
}

func TestRenameResource(t *testing.T) {
	root := renameProject(t)
	r, files := renameIn(t, root, "envs/prod", "aws_s3_bucket.logs", "audit")
	main := files["envs/prod/main.tf"]
	for _, want := range []string{
		`resource "aws_s3_bucket" "audit" {`,
		"bucket = aws_s3_bucket.audit.id",
		`"${aws_s3_bucket.audit.bucket} in ${module.net.vpc_id}"`,
		"from = aws_s3_bucket.old_logs\n  to   = aws_s3_bucket.logs",
		"to = aws_s3_bucket.audit\n  id = \"logs-eu\"",
		"moved {\n  from = aws_s3_bucket.logs\n  to   = aws_s3_bucket.audit\n}",
		`resource "aws_s3_bucket_versioning" "logs" {`,
	} {
		if !strings.Contains(main, want) {
			t.Errorf("missing %q in:\n%s", want, main)
		}
	}
	if !r.Moved || len(files) != 1 {
		t.Errorf("moved %v, files %v", r.Moved, r.Files)
	}
}

func TestRenameVariableFollowsCallersAndVariableFiles(t *testing.T) {
	root := renameProject(t)
	_, files := renameIn(t, root, "modules/net", "var.region", "aws_region")
	if !strings.Contains(files["modules/net/main.tf"], `variable "aws_region" {`) || !strings.Contains(files["modules/net/main.tf"], "Region = var.aws_region") {
		t.Errorf("module:\n%s", files["modules/net/main.tf"])
	}
	if !strings.Contains(files["envs/prod/main.tf"], "aws_region = var.region") {
		t.Errorf("the caller does not pass the new name:\n%s", files["envs/prod/main.tf"])
	}
	_, files = renameIn(t, root, "envs/prod", "var.region", "aws_region")
	if !strings.Contains(files["envs/prod/terraform.tfvars"], "aws_region = \"eu-central-1\"") || !strings.Contains(files["envs/prod/main.tf"], "region = var.aws_region") {
		t.Errorf("root rename: tfvars %q\nmain:\n%s", files["envs/prod/terraform.tfvars"], files["envs/prod/main.tf"])
	}
}

func TestRenameOutputFollowsReaders(t *testing.T) {
	root := renameProject(t)
	_, files := renameIn(t, root, "modules/net", "output.vpc_id", "id")
	if !strings.Contains(files["modules/net/main.tf"], `output "id" {`) || !strings.Contains(files["envs/prod/main.tf"], "value = module.net.id") ||
		!strings.Contains(files["envs/prod/main.tf"], "${module.net.id}") {
		t.Errorf("module output:\n%s\n%s", files["modules/net/main.tf"], files["envs/prod/main.tf"])
	}
	r, files := renameIn(t, root, "envs/prod", "output.vpc_id", "network_id")
	if !strings.Contains(files["envs/app/main.tf"], "data.terraform_remote_state.prod.outputs.network_id") {
		t.Errorf("the state reader does not follow:\n%s\nchanges %v", files["envs/app/main.tf"], r.Changes)
	}
}

func TestRenameRefusesTakenNames(t *testing.T) {
	root := renameProject(t)
	r, _ := renameIn(t, root, "envs/prod", "aws_s3_bucket.logs", "logs")
	if len(r.Problems) != 1 {
		t.Fatalf("renaming onto itself: %v", r.Problems)
	}
	ws, _ := terraform.Scan(root)
	if _, err := Rename(RenameOptions{Dir: filepath.Join(root, "envs/prod"), From: "aws_s3_bucket.nope", To: "x", Workspace: ws}); err == nil {
		t.Error("an object the module does not declare was renamed")
	}
	if _, err := Rename(RenameOptions{Dir: filepath.Join(root, "envs/prod"), From: "aws_s3_bucket.logs", To: "bad-name!", Workspace: ws}); err == nil {
		t.Error("an invalid name was accepted")
	}
}
