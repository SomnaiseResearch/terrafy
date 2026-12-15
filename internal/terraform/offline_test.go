package terraform

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestOfflineStatePlan plans against a state recorded in the sandbox
// (three SQS queues created with count) without credentials. It needs
// terraform and the AWS provider, so it runs only with
// TERRAFY_OFFLINE_PLAN_TEST=1 (TERRAFY_HOME selects the plugin cache).
func TestOfflineStatePlan(t *testing.T) {
	if os.Getenv("TERRAFY_OFFLINE_PLAN_TEST") == "" {
		t.Skip("set TERRAFY_OFFLINE_PLAN_TEST=1 (downloads the AWS provider unless it is cached)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	bin, err := Detect(ctx, "")
	if err != nil || bin == nil {
		t.Skip("terraform not found")
	}
	cache := ""
	if home := os.Getenv("TERRAFY_HOME"); home != "" {
		cache = filepath.Join(home, "cache", "plugins")
	}
	r := &Runner{Bin: bin, PluginCacheDir: cache, Timeout: 5 * time.Minute}
	start, err := os.ReadFile("testdata/offline/main.tf")
	if err != nil {
		t.Fatal(err)
	}
	state, err := os.ReadFile("testdata/offline/terraform.tfstate")
	if err != nil {
		t.Fatal(err)
	}
	forEach := strings.Replace(strings.Replace(string(start),
		"count = length(var.queues)", "for_each = toset(var.queues)", 1),
		"name  = \"atlas-${var.queues[count.index]}\"", "name     = \"atlas-${each.key}\"", 1)
	moved := forEach
	for i, k := range []string{"ingest", "resize", "notify"} {
		moved += "\nmoved {\n  from = aws_sqs_queue.worker[" + string(rune('0'+i)) + "]\n  to   = aws_sqs_queue.worker[\"" + k + "\"]\n}\n"
	}
	plan := func(src string) *Analysis {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), state, 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := ScanModule(dir)
		if err != nil {
			t.Fatal(err)
		}
		res, err := r.OfflineStatePlan(ctx, dir, dir, t.TempDir(), m, PlanOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return res.Analysis
	}
	if a := plan(string(start)); a.Delete+a.Replace+a.Create != 0 {
		t.Errorf("the unchanged configuration plans changes: %s", a.Summary())
	}
	if a := plan(moved); a.Delete+a.Replace+a.Create != 0 {
		t.Errorf("for_each with moved blocks should only move: %s", a.Summary())
	}
	if a := plan(forEach); a.Delete != 3 || a.Create != 3 {
		t.Errorf("for_each without moved blocks should destroy and create three queues: %s", a.Summary())
	}
}
