package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm/mock"
)

// TestOneIsSingular: limits of one say "1 model request" and "1 round".
func TestOneIsSingular(t *testing.T) {
	notices := func(events *[]Event) string {
		var b strings.Builder
		for _, e := range *events {
			if e.Kind == EvNotice {
				b.WriteString(e.Text + "\n")
			}
		}
		return b.String()
	}

	a, _, _, events := newTestAgent(t, mock.Turn{Calls: []mock.Call{{Name: "bash", Input: map[string]any{"command": "true"}}}})
	a.opts.MaxTurns = 1
	if err := a.Run(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	if got := notices(events); !strings.Contains(got, "Stopped after 1 model request (max_turns).") {
		t.Errorf("max_turns 1: %q", got)
	}

	a, _, _, events = newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "write", Input: map[string]any{"path": "main.tf", "content": "resource \"x\" \"y\" {}\n"}}}},
		mock.Turn{Text: "trying"}, mock.Turn{Text: "trying"})
	a.opts.Gate = &recordingGate{fails: 99}
	a.opts.GateRounds = 1
	if err := a.Run(context.Background(), "write main.tf"); err != nil {
		t.Fatal(err)
	}
	if got := notices(events); !strings.Contains(got, "blocking findings after 1 round, and") {
		t.Errorf("gate rounds 1: %q", got)
	}

	a, _, _, events = newTestAgent(t,
		mock.Turn{Text: "attempt 1"},
		mock.Turn{Text: `{"achieved": false, "reason": "not yet"}`},
		mock.Turn{Text: "attempt 2"},
		mock.Turn{Text: `{"achieved": false, "reason": "still not"}`},
	)
	a.SetGoal("impossible", 1)
	if err := a.Run(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	if got := notices(events); !strings.Contains(got, "The goal is not achieved after 1 round; stopping.") {
		t.Errorf("goal rounds 1: %q", got)
	}
}
