package scan

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestMergeCombinesToolsOnSameIssue(t *testing.T) {
	in := []Finding{
		{Tool: "trivy", RuleID: "AVD-AWS-0080", Title: "RDS encryption has not been enabled", Severity: "high", File: "aws.tf", Line: 42, Resource: "aws_db_instance.db"},
		{Tool: "checkov", RuleID: "CKV_AWS_16", Title: "Ensure all data stored in the RDS is securely encrypted at rest", Severity: "medium", File: "aws.tf", Line: 42, Resource: "aws_db_instance.db"},
		{Tool: "kics", RuleID: "08bd", Title: "DB Instance Storage Not Encrypted", Severity: "high", File: "aws.tf", Line: 50, Resource: "aws_db_instance.db"},
		{Tool: "checkov", RuleID: "CKV_AWS_157", Title: "Ensure that RDS instances have Multi-AZ enabled", Severity: "low", File: "aws.tf", Line: 42, Resource: "aws_db_instance.db"},
	}
	for i := range in {
		in[i].Topic = topicOf(in[i])
	}
	out := Merge(in)
	if len(out) != 2 {
		t.Fatalf("got %d findings, want 2: %+v", len(out), out)
	}
	if out[0].Severity != "high" || len(out[0].Also) != 2 {
		t.Fatalf("merged finding wrong: %+v", out[0])
	}
}

func TestNormalizeSeverity(t *testing.T) {
	for in, want := range map[string]string{"CRITICAL": "critical", "error": "high", "warning": "medium", "notice": "low", "UNKNOWN": "info"} {
		if got := NormalizeSeverity(in); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}

// TestScanFixture runs every installed scanner against a real directory.
// Set TERRAFY_SCAN_FIXTURE to run it.
func TestScanFixture(t *testing.T) {
	dir := os.Getenv("TERRAFY_SCAN_FIXTURE")
	if dir == "" {
		t.Skip("TERRAFY_SCAN_FIXTURE not set")
	}
	rep := Run(context.Background(), dir, Options{Env: Env{CacheDir: t.TempDir()}})
	t.Log("\n" + FormatReport(rep, 80))
	t.Logf("per tool %v, elapsed %v, errors %v", rep.PerTool, rep.Elapsed, rep.Errors)
	if len(rep.Ran) == 0 {
		t.Fatal("no scanner ran")
	}
	if len(rep.Findings) == 0 {
		t.Fatal("expected findings in the insecure fixture")
	}
}

func TestTrivyHints(t *testing.T) {
	if got := withHint("AVD-GCP-0030", "Disable project-wide SSH keys"); !strings.Contains(got, "unquoted true") || !strings.HasPrefix(got, "Disable project-wide SSH keys. ") {
		t.Errorf("hint: %q", got)
	}
	if got := withHint("AVD-AWS-9999", "Do X"); got != "Do X" {
		t.Errorf("no hint expected: %q", got)
	}
}
