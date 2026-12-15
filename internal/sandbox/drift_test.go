package sandbox

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestDriftInSandbox applies a queue in Floci, changes it outside
// Terraform with the AWS CLI, and checks that a refresh-only plan reports
// the drift with Terrafy's rating. Needs Docker and the AWS CLI; runs only
// with TERRAFY_SANDBOX_IT=1.
func TestDriftInSandbox(t *testing.T) {
	if os.Getenv("TERRAFY_SANDBOX_IT") == "" {
		t.Skip("set TERRAFY_SANDBOX_IT=1 (needs Docker and the AWS CLI)")
	}
	if _, err := exec.LookPath("aws"); err != nil {
		t.Skip("aws CLI not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	bin, err := terraform.Detect(ctx, "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	cache := ""
	if home := os.Getenv("TERRAFY_HOME"); home != "" {
		cache = filepath.Join(home, "cache", "plugins")
	}
	r := &terraform.Runner{Bin: bin, PluginCacheDir: cache, Timeout: 5 * time.Minute}
	eng, err := Resolve("floci")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	src := `terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

resource "aws_sqs_queue" "jobs" {
  name                       = "terrafy-drift-jobs"
  visibility_timeout_seconds = 30
}
`
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	err = Exclusive(ctx, eng.Name, func() error {
		inst, err := Start(ctx, eng, nil)
		if err != nil {
			return err
		}
		res := Apply(ctx, r, inst, ApplyOptions{Root: root, ModuleDir: root, Keep: true, WorkDir: t.TempDir()})
		if !res.Applied {
			t.Fatalf("apply: %s", res.Error)
		}
		defer func() { _ = Destroy(ctx, r, inst, res.CopyDir) }()
		// Change the queue outside Terraform.
		url := ""
		for _, kv := range inst.Env() {
			if strings.HasPrefix(kv, "AWS_ENDPOINT_URL=") {
				url = strings.TrimPrefix(kv, "AWS_ENDPOINT_URL=")
			}
		}
		get := exec.CommandContext(ctx, "aws", "sqs", "get-queue-url", "--queue-name", "terrafy-drift-jobs", "--endpoint-url", url, "--output", "text")
		get.Env = inst.Env()
		qurl, err := get.Output()
		if err != nil {
			t.Fatalf("get-queue-url: %v", err)
		}
		set := exec.CommandContext(ctx, "aws", "sqs", "set-queue-attributes", "--queue-url", strings.TrimSpace(string(qurl)),
			"--attributes", "VisibilityTimeout=120", "--endpoint-url", url)
		set.Env = inst.Env()
		if out, err := set.CombinedOutput(); err != nil {
			t.Fatalf("set-queue-attributes: %v %s", err, out)
		}
		plan, err := DriftJSON(ctx, r, inst, res.CopyDir)
		if err != nil {
			t.Fatal(err)
		}
		var p tfjson.Plan
		if err := json.Unmarshal(plan, &p); err != nil {
			t.Fatal(err)
		}
		a := terraform.Analyze(&p)
		if len(a.Drift) != 1 || a.Drift[0].Address != "aws_sqs_queue.jobs" {
			t.Fatalf("drift: %+v", a.Drift)
		}
		d := a.Drift[0]
		if !strings.Contains(strings.Join(d.ChangedKeys, ","), "visibility_timeout_seconds") || d.Risk != "medium" {
			t.Fatalf("drift entry: %+v", d)
		}
		t.Logf("drift: %s %s %v %s %v", d.Action, d.Address, d.ChangedKeys, d.Risk, d.Notes)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
