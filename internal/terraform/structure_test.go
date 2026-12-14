package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckStructure(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.tf", `
provider "aws" {
  region = "eu-central-1"
}

variable "Bucket-Name" {}

variable "env" {
  type        = string
  description = "Environment"
}

resource "aws_s3_bucket" "Logs" {
  bucket = "${var.env}"
}

resource "terraform_data" "marker" {}

module "vpc" {
  source = "terraform-aws-modules/vpc/aws"
}

module "pinned" {
  source  = "terraform-aws-modules/s3-bucket/aws"
  version = "~> 4.0"
}

module "git" {
  source = "git::https://example.com/net.git"
}

output "bucket" {
  value = aws_s3_bucket.Logs.id
}
`)
	m, err := ScanModule(dir)
	if err != nil {
		t.Fatal(err)
	}
	issues := CheckStructure(m, false)
	var got []string
	for _, i := range issues {
		got = append(got, i.Rule+": "+i.Message)
	}
	all := strings.Join(got, "\n")
	t.Log("\n" + all)
	for _, want := range []string{
		`provider "aws" is used but not declared`,
		"no required_version",
		`module "vpc" comes from the registry without a version`,
		`module "git" comes from git without ?ref=`,
		`variable "Bucket-Name" has no type or description`,
		`variable "Bucket-Name" is not snake_case`,
		`output "bucket" has no description`,
		"aws_s3_bucket.Logs is not snake_case",
		`write var.env instead of "${var.env}"`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing: %s", want)
		}
	}
	for _, notWant := range []string{`module "pinned"`, `variable "env"`, `provider "terraform"`, "provider-in-module"} {
		if strings.Contains(all, notWant) {
			t.Errorf("unexpected: %s", notWant)
		}
	}
	// A child module that configures providers.
	if is := CheckStructure(m, true); !strings.Contains(issuesText(is), "provider-in-module") {
		t.Error("child module with provider block not reported")
	}
}

func issuesText(is []StructureIssue) string {
	var s []string
	for _, i := range is {
		s = append(s, i.Rule)
	}
	return strings.Join(s, " ")
}
