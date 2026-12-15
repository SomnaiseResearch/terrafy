package tftools

import (
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// execRisk raises an action to dangerous when the configuration runs local
// programs in the given phases (plan, apply). Repositories are untrusted, and
// an external data source runs its program during a plain terraform plan.
func execRisk(a *tools.Action, dir string, phases ...string) {
	want := map[string]bool{}
	for _, p := range phases {
		want[p] = true
	}
	var found []string
	for _, c := range terraform.ExecConstructs(dir) {
		if want[c.Phase] {
			found = append(found, c.String())
		}
	}
	if len(found) == 0 {
		return
	}
	if a.Risk < tools.RiskDangerous {
		a.Risk = tools.RiskDangerous
	}
	a.Reasons = append(a.Reasons, "the configuration executes programs (external and local-exec run on this machine):")
	if len(found) > 6 {
		found = append(found[:6], "and more")
	}
	for _, f := range found {
		a.Reasons = append(a.Reasons, "  "+f)
	}
}
