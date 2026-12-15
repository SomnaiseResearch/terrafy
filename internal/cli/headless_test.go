package cli

import (
	"io"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// TestUnfinishedRuns: a run without an error can still leave the task
// undone, and CI must see that.
func TestUnfinishedRuns(t *testing.T) {
	cases := []struct {
		name   string
		goal   string
		events []agent.Event
		want   bool
	}{
		{"done", "", []agent.Event{{Kind: agent.EvTurnEnd, StopReason: llm.StopEndTurn}}, false},
		{"max turns", "", []agent.Event{{Kind: agent.EvTurnEnd, StopReason: llm.StopOther}}, true},
		{"refusal", "", []agent.Event{{Kind: agent.EvTurnEnd, StopReason: llm.StopRefusal}}, true},
		{"goal met", "tests pass", []agent.Event{{Kind: agent.EvGoal, GoalAchieved: true}, {Kind: agent.EvTurnEnd, StopReason: llm.StopEndTurn}}, false},
		{"goal not met", "tests pass", []agent.Event{{Kind: agent.EvGoal}, {Kind: agent.EvTurnEnd, StopReason: llm.StopEndTurn}}, true},
	}
	for _, c := range cases {
		h := &headless{format: "json", out: io.Discard, err: io.Discard}
		for _, e := range c.events {
			h.emit(e)
		}
		if got := h.unfinished(c.goal) != ""; got != c.want {
			t.Errorf("%s: unfinished = %v, want %v", c.name, got, c.want)
		}
	}
}
