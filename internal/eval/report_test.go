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

func TestMarkdownDifferences(t *testing.T) {
	rs := []Result{
		{Task: "ssh", Variant: "full", Checks: Checks{Syntax: true, Validate: true, Intent: true, Secure: true, Pass: true}},
		{Task: "ssh", Variant: "bare", Checks: Checks{Syntax: true, Validate: true, Intent: true, HighFindings: []string{"TFY-AWS-001 aws_security_group.web"}}},
		{Task: "same", Variant: "full", Checks: Checks{Pass: true}},
		{Task: "same", Variant: "bare", Checks: Checks{Pass: true}},
	}
	md := Markdown(rs, "m", time.Now())
	if !strings.Contains(md, "## Differences") || !strings.Contains(md, "| ssh | 0/1 | 1/1 | bare: security: TFY-AWS-001 aws_security_group.web |") {
		t.Fatalf("differences missing:\\n%s", md)
	}
	diff := md[strings.Index(md, "## Differences"):strings.Index(md, "## Per task")]
	if strings.Contains(diff, "| same |") {
		t.Error("a task both variants passed is listed")
	}
}

func TestMarkdownToolErrors(t *testing.T) {
	rs := []Result{
		{Task: "a", Variant: "full", Tools: map[string]int{"tf_plan": 2, "edit": 3}, ToolErrors: map[string]int{"tf_plan": 2},
			ErrorSamples: map[string][]string{"tf_plan": {"Error: No valid credential sources found"}}},
		{Task: "b", Variant: "full", Tools: map[string]int{"edit": 1}},
	}
	md := Markdown(rs, "m", time.Now())
	if !strings.Contains(md, "## Tool errors") || !strings.Contains(md, "| full | tf_plan | 2 | 2 | Error: No valid credential sources found |") {
		t.Fatalf("tool errors missing:\n%s", md)
	}
}
