package tftools

import (
	"strings"
	"testing"
)

// TestUserReportDropsAgentGuidance: people who run the check themselves
// see the report, not the instructions written for the agent.
func TestUserReportDropsAgentGuidance(t *testing.T) {
	report := "Module modules/app (main.tf):\n  MUST FIX aws_s3_bucket.logs\n"
	got := UserReport(gateGuidance + report)
	if got != report || strings.Contains(got, "mention them to the user") {
		t.Fatalf("got %q", got)
	}
}
