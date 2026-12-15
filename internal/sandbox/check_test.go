package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func TestApplyErrors(t *testing.T) {
	log := `aws_s3_bucket.logs: Creating...
╷
│ Error: creating S3 Bucket (acme-logs): operation error S3: CreateBucket, https response error StatusCode: 409, BucketAlreadyExists
│ 
│   with aws_s3_bucket.logs,
│   on main.tf line 1, in resource "aws_s3_bucket" "logs":
│    1: resource "aws_s3_bucket" "logs" {
│ 
╵
╷
│ Error: Invalid count argument
│ 
│   on main.tf line 9, in resource "aws_instance" "web":
╵
`
	got := ApplyErrors(log)
	if len(got) != 2 {
		t.Fatalf("got %d errors: %q", len(got), got)
	}
	if got[0] != "aws_s3_bucket.logs: creating S3 Bucket (acme-logs): operation error S3: CreateBucket, https response error StatusCode: 409, BucketAlreadyExists" {
		t.Errorf("first error: %q", got[0])
	}
	if got[1] != "Invalid count argument" {
		t.Errorf("second error (no with line): %q", got[1])
	}
}

func TestRequiredWithoutValues(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(`
variable "name" {
  type = string
}
variable "region" {
  type    = string
  default = "eu-central-1"
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	m := scanModuleForTest(t, dir)
	if got := MissingVariables(dir, m); len(got) != 1 || got[0] != "name" {
		t.Fatalf("missing = %v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "dev.auto.tfvars"), []byte(`name = "x"`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := MissingVariables(dir, m); got != nil {
		t.Fatalf("with an auto tfvars file: %v", got)
	}
}

func scanModuleForTest(t *testing.T, dir string) *terraform.Module {
	t.Helper()
	m, err := terraform.ScanModule(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestUnsupportedSeesChildModules: a provider of another cloud in a local
// child module, or only in required_providers, would run with the user's
// real credentials in a sandbox apply.
func TestUnsupportedSeesChildModules(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "main.tf"), `
terraform {
  required_providers {
    aws    = { source = "hashicorp/aws" }
    google = { source = "hashicorp/google" }
  }
}
resource "aws_s3_bucket" "b" { bucket = "x" }
resource "random_id" "r" { byte_length = 4 }
module "net" { source = "./modules/net" }
`)
	write(t, filepath.Join(root, "modules", "net", "main.tf"), `resource "azurerm_resource_group" "rg" {
  name     = "x"
  location = "westeurope"
}
`)
	m, err := terraform.ScanModule(root)
	if err != nil {
		t.Fatal(err)
	}
	got := Unsupported(m)
	if !slices.Equal(got, []string{"hashicorp/azurerm", "hashicorp/google"}) {
		t.Errorf("unsupported = %v, want azurerm and google", got)
	}
}

func TestLockedUnsupported(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".terraform.lock.hcl"), `
provider "registry.terraform.io/hashicorp/aws" {
  version = "6.0.0"
}

provider "registry.terraform.io/hashicorp/random" {
  version = "3.6.0"
}

provider "registry.terraform.io/hashicorp/awscc" {
  version = "1.0.0"
}
`)
	got, err := LockedUnsupported(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"registry.terraform.io/hashicorp/awscc"}) {
		t.Errorf("locked unsupported = %v, want only awscc", got)
	}
}
