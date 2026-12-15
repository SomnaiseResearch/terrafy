package scan

import (
	"strings"
	"testing"
)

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

func withTopics(fs []Finding) []Finding {
	for i := range fs {
		fs[i].Topic = topicOf(fs[i])
	}
	return fs
}

func TestConfirmedNeedsOwnRatings(t *testing.T) {
	merged := Merge(withTopics([]Finding{
		{Tool: "policy", RuleID: "TFY-AWS-007", Resource: "aws_s3_bucket.logs", File: "main.tf", Title: "S3 bucket has no public access block", Severity: "medium"},
		{Tool: "trivy", RuleID: "AVD-AWS-0086", Resource: "aws_s3_bucket.logs", File: "main.tf", Title: "S3 Access block should block public ACL", Severity: "high"},
	}))
	if len(merged) != 1 || merged[0].Severity != "high" {
		t.Fatalf("merge: %+v", merged)
	}
	if merged[0].ConfirmedAt("high") {
		t.Error("one tool's high rating plus a medium from the policy pack must not block at high")
	}
	if !merged[0].ConfirmedAt("medium") {
		t.Error("both tools rate it at least medium: it should block at medium")
	}
	two := Merge(withTopics([]Finding{
		{Tool: "trivy", RuleID: "AVD-AWS-0107", Resource: "aws_security_group.ssh", File: "main.tf", Title: "Unrestricted ingress to SSH", Severity: "high"},
		{Tool: "checkov", RuleID: "CKV_AWS_24", Resource: "aws_security_group.ssh", File: "main.tf", Title: "Ensure no security groups allow ingress from 0.0.0.0/0 to port 22 (SSH)", Severity: "high"},
	}))
	if len(two) != 1 || !two[0].ConfirmedAt("high") {
		t.Fatalf("two scanners agreeing should block: %+v", two)
	}
}

func TestCalibrationLowersOpenEgress(t *testing.T) {
	f := Finding{Tool: "trivy", RuleID: "AVD-AWS-0104", Severity: "critical", Title: "A security group rule should not allow unrestricted egress to any IP address."}
	calibrate(&f)
	if f.Severity != "low" || !strings.Contains(f.Description, "trivy rates it critical") {
		t.Fatalf("not calibrated: %+v", f)
	}
	other := Finding{Tool: "trivy", RuleID: "AVD-AWS-0107", Severity: "high"}
	calibrate(&other)
	if other.Severity != "high" {
		t.Errorf("an uncalibrated rule changed: %+v", other)
	}
}

func TestReportCloneIsDeep(t *testing.T) {
	r := &Report{Findings: []Finding{{Tool: "trivy", Also: []string{"a"}, Ratings: map[string]string{"trivy": "high"}}}, Counts: map[string]int{"high": 1}}
	c := r.Clone()
	c.Findings[0].Also[0] = "b"
	c.Findings[0].Ratings["trivy"] = "low"
	c.Counts["high"] = 2
	if r.Findings[0].Also[0] != "a" || r.Findings[0].Ratings["trivy"] != "high" || r.Counts["high"] != 1 {
		t.Fatalf("the clone shares data with the original: %+v", r)
	}
}

// TestUnsuppressibleGroupsStay: a secret in the code (TFY-GEN) cannot be
// accepted through the id another scanner gave the same finding.
func TestUnsuppressibleGroupsStay(t *testing.T) {
	fs := []Finding{{Tool: "policy", RuleID: "TFY-GEN-001", Resource: "aws_db_instance.db", Severity: "critical",
		Also: []string{"trivy:AVD-GEN-0001", "checkov:CKV_SECRET_6"}}}
	for _, id := range []string{"CKV_SECRET_6", "AVD-GEN-0001", "TFY-GEN-001"} {
		if out := ApplyIgnores(fs, map[string][]string{"aws_db_instance.db": {id}}); len(out) != 1 {
			t.Errorf("a comment with %s accepted the secret", id)
		}
	}
}
