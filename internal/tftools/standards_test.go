package tftools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/policy"
)

func TestCheckStandards(t *testing.T) {
	dir := t.TempDir()
	src := `provider "aws" {
  region = "us-east-1"
  default_tags {
    tags = {
      Environment = "prod"
      Project     = "lumen"
    }
  }
}

resource "aws_s3_bucket" "logs" {
  bucket = "logs"
  tags = {
    Name = "logs"
  }
}

resource "aws_s3_bucket" "data" {
  bucket = "data"
  tags   = var.tags
}

resource "aws_iam_role_policy" "p" {
  name   = "p"
  role   = "r"
  policy = "{}"
}

resource "azurerm_resource_group" "rg" {
  name     = "rg"
  location = "West Europe"
}

resource "google_storage_bucket" "b" {
  name     = "b"
  location = "europe-west3"
  labels = {
    owner = "x"
  }
}

variable "tags" {
  type = map(string)
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := policy.FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Schemas: buckets, groups and Google buckets take tags or labels,
	// role policies do not.
	hasAttr := func(typ, attr string) (bool, bool) {
		switch typ {
		case "aws_s3_bucket", "azurerm_resource_group":
			return attr == "tags", true
		case "google_storage_bucket":
			return attr == "labels", true
		case "aws_iam_role_policy":
			return false, true
		}
		return false, false
	}
	std := config.Standards{RequiredTags: []string{"Environment", "ManagedBy", "Name", "Project"}, AllowedRegions: []string{"eu-central-1", "westeurope", "europe-west3"}}
	got := strings.Join(checkStandards(in, std, hasAttr, defaultKeys(in), nil), "\n")
	for _, want := range []string{
		"main.tf:1: provider aws uses region us-east-1, which the team standards do not allow",
		"aws_s3_bucket.logs lacks the tags ManagedBy that the team standards require; add them to its tags or the provider's default_tags.",
		"azurerm_resource_group.rg lacks the tags Environment, ManagedBy, Name, Project",
		"google_storage_bucket.b lacks the labels Environment, ManagedBy, Name, Project",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, not := range []string{"aws_s3_bucket.data", "aws_iam_role_policy", "location West Europe", "location europe-west3"} {
		if strings.Contains(got, not) {
			t.Errorf("unexpected %q in:\n%s", not, got)
		}
	}
}
