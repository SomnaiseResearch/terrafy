package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func TestModuleDocs(t *testing.T) {
	root := t.TempDir()
	mod := filepath.Join(root, "modules", "queue")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	src := `terraform {
  required_version = ">= 1.9"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

variable "name" {
  type        = string
  description = "Queue name | with a pipe"
}

variable "retention" {
  type    = number
  default = 345600
}

resource "aws_sqs_queue" "this" {
  name                      = var.name
  message_retention_seconds = var.retention
}

resource "aws_sqs_queue" "dlq" {
  name = "${var.name}-dlq"
}

output "arn" {
  value       = aws_sqs_queue.this.arn
  description = "Queue ARN"
}
`
	if err := os.WriteFile(filepath.Join(mod, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	readme := "# Queue\n\nHand-written intro.\n\n<!-- BEGIN_TF_DOCS -->\nold\n<!-- END_TF_DOCS -->\n\nFooter.\n"
	if err := os.WriteFile(filepath.Join(mod, "README.md"), []byte(readme), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := ModuleDocsTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"dir":"modules/queue"}`))
	if res.IsError || !strings.Contains(res.Content, "updated the section between the terraform-docs markers") {
		t.Fatalf("%+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(mod, "README.md"))
	got := string(data)
	for _, want := range []string{
		"Hand-written intro.", "Footer.",
		"| terraform | >= 1.9 |", "| aws | ~> 6.0 |", "| aws | hashicorp/aws |",
		"| aws_sqs_queue.dlq | resource |",
		"| name | Queue name \\| with a pipe | `string` | n/a | yes |",
		"| retention |  | `number` | `345600` | no |",
		"| arn | Queue ARN |",
		"```mermaid\nflowchart LR",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\nold\n") {
		t.Error("the old section stayed")
	}
	// A second run changes nothing.
	if res := (ModuleDocsTool{E: e}).Run(context.Background(), env, json.RawMessage(`{"dir":"modules/queue"}`)); !strings.Contains(res.Content, "up to date") {
		t.Errorf("second run: %s", res.Content)
	}
}
