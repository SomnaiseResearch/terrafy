package split

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/sandbox"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestProveLive applies a root module in the sandbox and keeps it, splits
// its queue and topic into a new root module with the real state, and
// proves the split: both halves plan with no change. Runs only with
// TERRAFY_SANDBOX_IT=<engine>; the emulator keeps the objects until it
// stops.
func TestProveLive(t *testing.T) {
	name := os.Getenv("TERRAFY_SANDBOX_IT")
	if name == "" {
		t.Skip("TERRAFY_SANDBOX_IT not set")
	}
	ctx := context.Background()
	eng, err := sandbox.Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	bin, err := terraform.Detect(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprint(time.Now().UnixNano() % 1000000)
	project := t.TempDir()
	dir := filepath.Join(project, "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := `terraform {
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
}

provider "aws" {
  region = "us-east-1"
}

resource "aws_sqs_queue" "jobs" {
  name = "split-jobs-` + suffix + `"
}

resource "aws_sns_topic" "events" {
  name = "split-events-` + suffix + `"
}

resource "aws_ssm_parameter" "queue" {
  name  = "/split/` + suffix + `/queue"
  type  = "String"
  value = aws_sqs_queue.jobs.arn
}

output "topic_arn" {
  value = aws_sns_topic.events.arn
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	inst, err := sandbox.Start(ctx, eng, func(s string) { t.Log(s) })
	if err != nil {
		t.Fatal(err)
	}
	r := &terraform.Runner{Bin: bin, PluginCacheDir: os.Getenv("TF_PLUGIN_CACHE_DIR")}
	res := sandbox.Apply(ctx, r, inst, sandbox.ApplyOptions{Root: project, ModuleDir: dir, WorkDir: t.TempDir(), Keep: true})
	if !res.Applied {
		t.Fatalf("apply: %s", res.Error)
	}
	state, err := os.ReadFile(filepath.Join(res.CopyDir, "app", "terraform.tfstate"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), state, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := Analyze(Options{Dir: dir, Move: []string{"aws_sqs_queue.jobs", "aws_sns_topic.events"}, To: filepath.Join(project, "messaging")})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Problems) > 0 {
		t.Fatalf("problems: %v", p.Problems)
	}
	t.Logf("imports: %+v", p.Imports)
	proof, err := Prove(ctx, r, project, p)
	if err != nil {
		t.Fatal(err)
	}
	if !proof.Valid || !proof.Planned || len(proof.Changes) > 0 {
		t.Fatalf("proof: %+v", proof)
	}
	// A split that drops what the parameter reads is caught.
	broken := strings.Replace(string(p.Files[filepath.Join(dir, "main.tf")]), "data.terraform_remote_state.messaging.outputs.aws_sqs_queue_jobs_arn", `"arn:aws:sqs:us-east-1:000000000000:other"`, 1)
	p.Files[filepath.Join(dir, "main.tf")] = []byte(broken)
	proof, err = Prove(ctx, r, project, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(proof.Changes) == 0 {
		t.Fatalf("a changed value went unnoticed: %+v", proof)
	}
	t.Logf("caught: %v", proof.Changes)
}
