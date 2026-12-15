package sandbox

import (
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestSecondPlanText: the agent learns whether the configuration
// converged, and for a perpetual diff which resources and attributes
// change and where to look for the cause.
func TestSecondPlanText(t *testing.T) {
	ok := &Result{Applied: true, SecondPlanChecked: true}
	if got := ok.secondPlanText(); !strings.Contains(got, "no changes, the configuration converges") {
		t.Fatalf("converged: %q", got)
	}
	diff := &Result{Applied: true, SecondPlanChecked: true, SecondPlan: []terraform.Change{
		{Address: "aws_security_group.app", Action: "update", ChangedKeys: []string{"ingress"}},
	}}
	got := diff.secondPlanText()
	for _, want := range []string{"NOT empty: 1 change(s)", "aws_security_group.app (update: ingress)", "ignore_changes is only right"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if got := (&Result{Applied: true, SecondPlanError: "boom"}).secondPlanText(); !strings.Contains(got, "could not run: boom") {
		t.Fatalf("error: %q", got)
	}
	if got := (&Result{Applied: false, SecondPlanChecked: true}).secondPlanText(); got != "" {
		t.Fatalf("a failed apply reported a second plan: %q", got)
	}
}
