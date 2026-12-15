package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func TestEnvDropsRealCredentials(t *testing.T) {
	t.Setenv("AWS_PROFILE", "production")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAREALKEY000000000")
	inst := newInstance(Engines["moto"])
	for _, kv := range inst.Env() {
		if kv == "AWS_PROFILE=production" || kv == "AWS_ACCESS_KEY_ID=AKIAREALKEY000000000" {
			t.Fatalf("real credential leaked into the sandbox environment: %s", kv)
		}
	}
}

func TestOverridesPinAccount(t *testing.T) {
	dir := t.TempDir()
	m := &terraform.Module{ProviderConfigs: []string{"aws", "aws.west"}, Backend: "s3"}
	if err := overrides(dir, m, newInstance(Engines["aws-emulator"])); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "zz_terrafy_sandbox_override.tf"))
	s := string(data)
	for _, want := range []string{`allowed_account_ids = ["000000000000"]`, `alias = "west"`, `backend "local"`} {
		if !strings.Contains(s, want) {
			t.Errorf("override lacks %s:\n%s", want, s)
		}
	}
}

// TestSandboxApply applies a small module against a real emulator.
// Set TERRAFY_SANDBOX_IT=<engine> to run it (needs Docker and terraform).
func TestSandboxApply(t *testing.T) {
	name := os.Getenv("TERRAFY_SANDBOX_IT")
	if name == "" {
		t.Skip("TERRAFY_SANDBOX_IT not set")
	}
	ctx := context.Background()
	eng, err := Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	bin, err := terraform.Detect(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	mod := filepath.Join(root, "envs", "dev")
	_ = os.MkdirAll(mod, 0o755)
	tf := `terraform {
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
}
provider "aws" {
  region = "us-east-1"
}
resource "aws_sqs_queue" "jobs" {
  name                      = "terrafy-jobs"
  message_retention_seconds = 86400
}
resource "aws_dynamodb_table" "locks" {
  name         = "terrafy-locks"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "LockID"
  attribute {
    name = "LockID"
    type = "S"
  }
}
output "queue_url" { value = aws_sqs_queue.jobs.url }
`
	verify := []string{"aws sqs list-queues --output text", "aws dynamodb list-tables --output text"}
	if os.Getenv("TERRAFY_SANDBOX_S3") == "1" {
		tf += `
resource "aws_s3_bucket" "logs" {
  bucket = "terrafy-sandbox-logs"
}
resource "aws_s3_bucket_versioning" "logs" {
  bucket = aws_s3_bucket.logs.id
  versioning_configuration {
    status = "Enabled"
  }
}
`
		verify = append(verify, "aws s3api get-bucket-versioning --bucket terrafy-sandbox-logs")
	}
	if err := os.WriteFile(filepath.Join(mod, "main.tf"), []byte(tf), 0o644); err != nil {
		t.Fatal(err)
	}
	inst, err := Start(ctx, eng, func(s string) { t.Log(s) })
	if err != nil {
		t.Fatal(err)
	}
	cache := os.Getenv("TF_PLUGIN_CACHE_DIR")
	r := &terraform.Runner{Bin: bin, PluginCacheDir: cache}
	work := t.TempDir()
	res := Apply(ctx, r, inst, ApplyOptions{Root: root, ModuleDir: mod, WorkDir: work,
		Verify: verify})
	t.Log("\n" + res.Summary())
	if !res.Applied {
		t.Fatalf("apply failed: %s", res.Error)
	}
	if entries, _ := os.ReadDir(work); res.Destroyed && len(entries) > 0 {
		t.Errorf("the project copy stayed after a clean destroy: %v", entries)
	}
	if !res.Destroyed {
		t.Errorf("destroy failed")
	}
}

func TestClientEnvLeavesProfilesAlone(t *testing.T) {
	inst := &Instance{Engine: Engine{Name: "floci"}, Endpoint: "http://127.0.0.1:4566"}
	for _, kv := range inst.ClientEnv() {
		if strings.HasPrefix(kv, "AWS_PROFILE=") || strings.HasPrefix(kv, "AWS_SESSION_TOKEN=") {
			t.Errorf("ClientEnv sets %s; the AWS CLI fails on an empty profile", kv)
		}
	}
}
