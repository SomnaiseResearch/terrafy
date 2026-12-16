package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestSandboxRecordsCalls applies a bucket with versioning and a queue in
// the emulator with RecordCalls and checks that the requests of each phase
// are there. Runs only with TERRAFY_SANDBOX_IT=<engine>.
func TestSandboxRecordsCalls(t *testing.T) {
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
	tf := `terraform {
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
}
provider "aws" {
  region = "us-east-1"
}
resource "aws_s3_bucket" "logs" {
  bucket = "terrafy-calls-logs"
}
resource "aws_s3_bucket_versioning" "logs" {
  bucket = aws_s3_bucket.logs.id
  versioning_configuration {
    status = "Enabled"
  }
}
resource "aws_sqs_queue" "jobs" {
  name = "terrafy-calls-jobs"
}
`
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(tf), 0o644); err != nil {
		t.Fatal(err)
	}
	inst, err := Start(ctx, eng, func(s string) { t.Log(s) })
	if err != nil {
		t.Fatal(err)
	}
	r := &terraform.Runner{Bin: bin, PluginCacheDir: os.Getenv("TF_PLUGIN_CACHE_DIR")}
	res := Apply(ctx, r, inst, ApplyOptions{Root: root, ModuleDir: root, WorkDir: t.TempDir(), RecordCalls: true})
	if !res.Applied || !res.Destroyed {
		t.Fatalf("apply %v destroy %v: %s", res.Applied, res.Destroyed, res.Error)
	}
	var lines []string
	for _, c := range res.Calls {
		lines = append(lines, c.Phase+" "+c.Service+":"+c.Operation+" ("+c.ResourceType+")")
	}
	got := strings.Join(lines, "\n")
	t.Log("\n" + got)
	for _, want := range []string{"apply S3:CreateBucket", "apply S3:PutBucketVersioning", "apply SQS:CreateQueue", "destroy SQS:DeleteQueue", "destroy S3:DeleteBucket", "plan SQS:GetQueueAttributes"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
}
