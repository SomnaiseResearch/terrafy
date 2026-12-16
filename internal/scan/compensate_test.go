package scan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
)

func TestCloudFrontV2LoggingIsNotMissingLogging(t *testing.T) {
	logging := Finding{Tool: "trivy", RuleID: "AVD-AWS-0010", Title: "CloudFront distribution does not have logging enabled", Resource: "aws_cloudfront_distribution.cdn", Severity: "medium"}
	other := Finding{Tool: "trivy", RuleID: "AVD-AWS-0011", Title: "CloudFront distribution does not have a WAF", Resource: "aws_cloudfront_distribution.cdn", Severity: "high"}
	for _, c := range []struct {
		name, src string
		kept      int
	}{
		{"v2 logging", `resource "aws_cloudfront_distribution" "cdn" {}
resource "aws_cloudwatch_log_delivery_source" "cdn" {
  name         = "cdn"
  log_type     = "ACCESS_LOGS"
  resource_arn = aws_cloudfront_distribution.cdn.arn
}
`, 1},
		{"no logging", `resource "aws_cloudfront_distribution" "cdn" {}
`, 2},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(c.src), 0o644); err != nil {
			t.Fatal(err)
		}
		in, err := policy.FromConfig(dir)
		if err != nil {
			t.Fatal(err)
		}
		out, notes := Compensate([]Finding{logging, other}, in)
		if len(out) != c.kept {
			t.Errorf("%s: kept %d findings, want %d", c.name, len(out), c.kept)
		}
		if c.kept == 1 && (len(notes) != 1 || !strings.Contains(notes[0], "standard logging v2 through aws_cloudwatch_log_delivery_source.cdn")) {
			t.Errorf("%s: notes %v", c.name, notes)
		}
	}
}
