package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func TestNamesOfAddsTheLogGroupLambdaMakes(t *testing.T) {
	got := namesOf(map[string][]string{"aws_lambda_function": {"resize"}, "aws_s3_bucket": {"img"}})
	var s []string
	for _, n := range got {
		s = append(s, n.String())
	}
	if strings.Join(s, ", ") != "aws_cloudwatch_log_group /aws/lambda/resize, aws_lambda_function resize, aws_s3_bucket img" {
		t.Fatalf("names: %v", s)
	}
}

func TestConfigNamesUseTheVariableValues(t *testing.T) {
	dir := t.TempDir()
	src := "variable \"env\" {\n  type = string\n}\n\nresource \"aws_sqs_queue\" \"q\" {\n  name = \"jobs-${var.env}\"\n}\n\nresource \"aws_s3_bucket\" \"b\" {\n  bucket = \"logs-${var.env}\"\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terraform.tfvars"), []byte("env = \"dev\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := configNames(dir, ApplyOptions{})
	if strings.Join(got["aws_sqs_queue"], ",") != "jobs-dev" || strings.Join(got["aws_s3_bucket"], ",") != "logs-dev" {
		t.Fatalf("from tfvars: %v", got)
	}
	got = configNames(dir, ApplyOptions{Vars: map[string]string{"env": "ci"}})
	if strings.Join(got["aws_sqs_queue"], ",") != "jobs-ci" {
		t.Fatalf("from vars: %v", got)
	}
}

// TestSandboxClearsLeftovers: an earlier run left a log group under a name
// the configuration gives; the run removes it first instead of failing
// with "already exists", and reports a clean destroy. TERRAFY_SANDBOX_IT=<engine>.
func TestSandboxClearsLeftovers(t *testing.T) {
	name := os.Getenv("TERRAFY_SANDBOX_IT")
	if name == "" {
		t.Skip("TERRAFY_SANDBOX_IT not set")
	}
	if _, err := exec.LookPath("aws"); err != nil {
		t.Skip("the AWS CLI is not installed")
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
resource "aws_cloudwatch_log_group" "app" {
  name = "terrafy-hygiene-app"
}
resource "aws_sqs_queue" "jobs" {
  name = "terrafy-hygiene-jobs"
}
`
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(tf), 0o644); err != nil {
		t.Fatal(err)
	}
	inst, err := Start(ctx, eng, func(s string) { t.Log(s) })
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := aws(ctx, inst.Env(), "logs", "create-log-group", "--log-group-name", "terrafy-hygiene-app"); !ok {
		t.Fatal("could not plant the leftover")
	}
	r := &terraform.Runner{Bin: bin, PluginCacheDir: os.Getenv("TF_PLUGIN_CACHE_DIR")}
	res := Apply(ctx, r, inst, ApplyOptions{Root: root, ModuleDir: root, WorkDir: t.TempDir()})
	t.Log("\n" + res.Summary())
	if !res.Applied {
		t.Fatalf("apply failed: %s", res.Error)
	}
	if strings.Join(res.Cleaned, ",") != "aws_cloudwatch_log_group terrafy-hygiene-app" {
		t.Errorf("cleaned: %v", res.Cleaned)
	}
	if !res.Destroyed || len(res.StateLeft) > 0 || len(res.Stuck) > 0 {
		t.Errorf("destroy report: destroyed %v, left %v, stuck %v", res.Destroyed, res.StateLeft, res.Stuck)
	}
	if exists(ctx, inst.Env(), named{"aws_cloudwatch_log_group", "terrafy-hygiene-app"}) {
		t.Error("the log group is still in the emulator")
	}
}
