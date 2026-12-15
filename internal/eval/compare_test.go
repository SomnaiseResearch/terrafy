package eval

import (
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	a := []Result{
		{Task: "t1", Variant: "full", ToolCalls: 10, Requests: 5, Seconds: 50, Checks: Checks{Pass: true}},
		{Task: "t2", Variant: "full", ToolCalls: 20, Requests: 9, Seconds: 90, Checks: Checks{Pass: false}},
	}
	b := []Result{
		{Task: "t1", Variant: "full", ToolCalls: 6, Requests: 3, Seconds: 40, Checks: Checks{Pass: true}},
		{Task: "t2", Variant: "full", AgentError: "stream: read tcp", Checks: Checks{}},
	}
	out := Compare("A", a, "B", b)
	for _, want := range []string{
		"| full: all checks | 1/2 | 1/1 |",
		"| full: tool calls (1 shared tasks) | 10.0 | 6.0 |",
		"| full: model requests | 5.0 | 3.0 |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestCompareAcrossVariants(t *testing.T) {
	a := []Result{{Task: "t1", Variant: "full", ToolCalls: 10, Requests: 4, Checks: Checks{Pass: true}}}
	b := []Result{{Task: "t1", Variant: "bare", ToolCalls: 6, Requests: 5, Checks: Checks{Pass: false}}}
	out := Compare("R9", a, "R10", b)
	for _, want := range []string{"| full vs bare: all checks | 1/1 | 0/1 |", "| full vs bare: model requests | 4.0 | 5.0 |"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
