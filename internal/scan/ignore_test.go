package scan

import "testing"

func TestApplyIgnoresCoversMergedScanners(t *testing.T) {
	fs := []Finding{
		{Tool: "policy", RuleID: "TFY-AWS-008", Resource: "aws_s3_bucket_public_access_block.site", Severity: "high", Also: []string{"trivy:AVD-AWS-0087", "checkov:CKV_AWS_54"}},
		{Tool: "trivy", RuleID: "AVD-AWS-0132", Resource: "aws_s3_bucket.site", Severity: "high"},
	}
	// The suppression names the checkov id; it accepts the whole merged group.
	out := ApplyIgnores(fs, map[string][]string{"aws_s3_bucket_public_access_block.site": {"CKV_AWS_54"}})
	if len(out) != 1 || out[0].RuleID != "AVD-AWS-0132" {
		t.Fatalf("got %+v", out)
	}
	if got := fs[0].Tools(); len(got) != 3 {
		t.Fatalf("tools %v", got)
	}
}
