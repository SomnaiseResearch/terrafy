package tftools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

const mocksModule = `terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

data "aws_iam_policy_document" "assume" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "fn" {
  name               = "fn"
  assume_role_policy = data.aws_iam_policy_document.assume.json
}

resource "aws_apigatewayv2_api" "api" {
  name          = "api"
  protocol_type = "HTTP"
}

resource "aws_lambda_function" "fn" {
  function_name = "fn"
  role          = aws_iam_role.fn.arn
  handler       = "index.handler"
  runtime       = "python3.12"
  filename      = "fn.zip"
}

resource "aws_lambda_permission" "api" {
  statement_id  = "api"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.fn.function_name
  principal     = "apigateway.amazonaws.com"
  source_arn    = "${aws_apigatewayv2_api.api.execution_arn}/*"
}

output "role_arn" {
  value = aws_iam_role.fn.arn
}
`

const mocksTest = `%s

run "apply_with_mocks" {
  assert {
    condition     = startswith(output.role_arn, "arn:aws:iam::")
    error_message = "the role ARN is not an IAM ARN"
  }
}
`

func TestMocksToolUnit(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(mocksModule), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := MocksTool{E: e}.Run(context.Background(), env, json.RawMessage(`{}`))
	if res.IsError {
		t.Fatal(res.Content)
	}
	data, err := os.ReadFile(filepath.Join(root, "tests", "mocks", "aws", "terrafy.tfmock.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`mock_data "aws_iam_policy_document"`, `json = "{\"Version\":\"2012-10-17\",\"Statement\":[]}"`,
		`mock_resource "aws_iam_role"`, `arn = "arn:aws:iam::123456789012:role/mock"`,
		`mock_resource "aws_apigatewayv2_api"`, `execution_arn = "arn:aws:execute-api:us-east-1:123456789012:abcdef1234"`,
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q in:\n%s", want, data)
		}
	}
	if !strings.Contains(res.Content, "mock_provider \"aws\" {\n  source = \"./tests/mocks/aws\"\n}") {
		t.Errorf("no mock_provider block:\n%s", res.Content)
	}
}

// TestMocksMakeTerraformTestPass runs terraform test on a Lambda behind
// an API: with plain mocks the provider rejects the random role ARN and
// policy JSON, with tf_mocks' data it passes. TERRAFY_OFFLINE_PLAN_TEST=1
// (needs terraform and the AWS provider; TERRAFY_HOME selects the cache).
func TestMocksMakeTerraformTestPass(t *testing.T) {
	if os.Getenv("TERRAFY_OFFLINE_PLAN_TEST") == "" {
		t.Skip("set TERRAFY_OFFLINE_PLAN_TEST=1 (downloads the AWS provider unless it is cached)")
	}
	bin, err := terraform.Detect(context.Background(), "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(mocksModule), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	home := os.Getenv("TERRAFY_HOME")
	run := func(args ...string) (string, error) {
		cmd := exec.Command(bin.Path, args...)
		cmd.Dir = root
		cmd.Env = os.Environ()
		if home != "" {
			cmd.Env = append(cmd.Env, "TF_PLUGIN_CACHE_DIR="+filepath.Join(home, "cache", "plugins"))
		}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("init", "-backend=false", "-input=false"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	plain := strings.Replace(mocksTest, "%s", "mock_provider \"aws\" {}", 1)
	if err := os.WriteFile(filepath.Join(root, "tests", "main.tftest.hcl"), []byte(plain), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("test"); err == nil {
		t.Fatalf("plain mocks passed, so the test proves nothing:\n%s", out)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), bin)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	if res := (MocksTool{E: e}).Run(context.Background(), env, json.RawMessage(`{}`)); res.IsError {
		t.Fatal(res.Content)
	}
	withData := strings.Replace(mocksTest, "%s", "mock_provider \"aws\" {\n  source = \"./tests/mocks/aws\"\n}", 1)
	if err := os.WriteFile(filepath.Join(root, "tests", "main.tftest.hcl"), []byte(withData), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("test"); err != nil {
		t.Fatalf("with the mock data: %v\n%s", err, out)
	}
}
