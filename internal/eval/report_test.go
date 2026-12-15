package eval

import (
	"strings"
	"testing"
	"time"
)

// Every row of the summary table needs as many cells as its header, with
// and without the optional state and deploy columns.
func TestMarkdownSummaryColumns(t *testing.T) {
	base := []Result{
		{Task: "a", Variant: "full", Checks: Checks{Syntax: true, Validate: true, Intent: true, Secure: true, Pass: true}},
		{Task: "a", Variant: "bare", Checks: Checks{Syntax: true}},
	}
	withState := append([]Result(nil), base...)
	withState[0].Checks.State = DeployPass
	withState[1].Checks.State = DeployFail
	withAll := append([]Result(nil), withState...)
	withAll[0].Checks.Deploy = DeployPass
	for name, rs := range map[string][]Result{"plain": base, "state": withState, "state and deploy": withAll} {
		md := Markdown(rs, "m", time.Now())
		var table []string
		for _, line := range strings.Split(md, "\n") {
			if strings.HasPrefix(line, "| Task |") {
				break
			}
			if strings.HasPrefix(line, "|") {
				table = append(table, line)
			}
		}
		if len(table) != 4 {
			t.Fatalf("%s: summary table has %d lines:\n%s", name, len(table), md)
		}
		want := strings.Count(table[0], "|")
		for _, row := range table[1:] {
			if got := strings.Count(row, "|"); got != want {
				t.Errorf("%s: row has %d separators, header %d:\n%s\n%s", name, got, want, table[0], row)
			}
		}
	}
}
