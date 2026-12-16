package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

const renameProject = `terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

provider "aws" {
  region = "eu-central-1"
}

resource "aws_sqs_queue" "jobs" {
  count = 2
  name  = "jobs-${count.index}"
}

resource "aws_sqs_queue_policy" "jobs" {
  count     = 2
  queue_url = aws_sqs_queue.jobs[count.index].url
  policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Deny", Principal = "*", Action = "sqs:*", Resource = aws_sqs_queue.jobs[count.index].arn, Condition = { Bool = { "aws:SecureTransport" = "false" } } }]
  })
}

output "queue_urls" {
  value = aws_sqs_queue.jobs[*].url
}
`

// TestRenameIsProven renames a counted queue with a policy and an output
// that read it, and proves with a virtual plan that only moves happen.
// TERRAFY_OFFLINE_PLAN_TEST=1 (needs terraform 1.11+ and the AWS
// provider; TERRAFY_HOME selects the plugin cache).
func TestRenameIsProven(t *testing.T) {
	if os.Getenv("TERRAFY_OFFLINE_PLAN_TEST") == "" {
		t.Skip("set TERRAFY_OFFLINE_PLAN_TEST=1 (downloads the AWS provider unless it is cached)")
	}
	bin, err := terraform.Detect(context.Background(), "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(renameProject), 0o644); err != nil {
		t.Fatal(err)
	}
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		home = t.TempDir()
	}
	cfg := config.Defaults()
	cfg.Terraform.PluginCacheDir = filepath.Join(home, "cache", "plugins")
	e := NewEngine(root, home, cfg, bin)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20, Checkpoints: tools.NewCheckpoints()}
	res := RenameTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"from":"aws_sqs_queue.jobs","to":"work","write":true}`))
	if res.IsError || !strings.Contains(res.Content, "Proven in root module:") || !strings.Contains(res.Content, "2 moved") {
		t.Fatalf("%s", res.Content)
	}
	data, _ := os.ReadFile(filepath.Join(root, "main.tf"))
	for _, want := range []string{`resource "aws_sqs_queue" "work"`, "aws_sqs_queue.work[count.index].url", "aws_sqs_queue.work[*].url", "to   = aws_sqs_queue.work"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q in:\n%s", want, data)
		}
	}
}
