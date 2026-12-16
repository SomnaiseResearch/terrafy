package tftools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/policy"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func TestStandardsRequireCMKAndModuleSources(t *testing.T) {
	dir := t.TempDir()
	src := `variable "key" {
  type = string
}

resource "aws_sqs_queue" "with_key" {
  kms_master_key_id = "alias/app"
}

resource "aws_sqs_queue" "without" {}

resource "aws_sqs_queue" "from_var" {
  kms_master_key_id = var.key
}

resource "aws_dynamodb_table" "with_key" {
  name     = "t"
  hash_key = "id"
  server_side_encryption {
    enabled     = true
    kms_key_arn = "arn:aws:kms:eu-central-1:111122223333:key/abc"
  }
}

resource "aws_dynamodb_table" "aws_owned" {
  name     = "t2"
  hash_key = "id"
}

resource "aws_s3_bucket" "encrypted" {
  bucket = "enc"
}

resource "aws_s3_bucket_server_side_encryption_configuration" "encrypted" {
  bucket = aws_s3_bucket.encrypted.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm     = "aws:kms"
      kms_master_key_id = "alias/app"
    }
  }
}

resource "aws_s3_bucket" "plain" {
  bucket = "plain"
}

module "vpc" {
  source = "terraform-aws-modules/vpc/aws"
}

module "internal" {
  source = "app.terraform.io/acme/network/aws"
}

module "local" {
  source = "./modules/x"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := policy.FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	std := config.Standards{RequireCMK: true, AllowedModuleSources: []string{"app.terraform.io/acme/*"}}
	got := strings.Join(checkStandards(in, std, func(string, string) (bool, bool) { return false, false }, nil, nil), "\n")
	for _, want := range []string{
		"aws_sqs_queue.without has no customer managed KMS key (kms_master_key_id)",
		"aws_dynamodb_table.aws_owned has no customer managed KMS key (server_side_encryption.kms_key_arn)",
		"aws_s3_bucket.plain has no customer managed KMS key",
		`module "vpc" comes from terraform-aws-modules/vpc/aws, which the team standards do not allow`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, not := range []string{"with_key", "from_var", "aws_s3_bucket.encrypted", `module "internal"`, `module "local"`} {
		if strings.Contains(got, not) {
			t.Errorf("%s is reported:\n%s", not, got)
		}
	}
}

func TestProtectedEnvironments(t *testing.T) {
	std := config.Standards{Protected: []string{"envs/prod", "*:prod", "infra:stage"}}
	for _, c := range []struct {
		rel, ws string
		want    bool
	}{
		{"envs/prod", "default", true},
		{"envs/stage", "default", false},
		{"infra", "prod", true},
		{"infra", "stage", true},
		{"infra", "dev", false},
		{"other", "stage", false},
	} {
		if _, got := protectedEnv(std, c.rel, c.ws); got != c.want {
			t.Errorf("%s:%s protected %v, want %v", c.rel, c.ws, got, c.want)
		}
	}
	root := t.TempDir()
	prod := filepath.Join(root, "envs", "prod")
	if err := os.MkdirAll(prod, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Standards = std
	cfg.Target = "cloud"
	e := NewEngine(root, t.TempDir(), cfg, nil)
	a, err := ApplyTool{E: e}.Describe(&tools.Env{Root: root, WorkDir: root}, json.RawMessage(`{"dir":"envs/prod"}`))
	if err != nil || a.Risk != tools.RiskForbidden || !strings.Contains(strings.Join(a.Reasons, " "), "protect this environment (envs/prod)") {
		t.Fatalf("apply of a protected environment: %+v %v", a, err)
	}
}
