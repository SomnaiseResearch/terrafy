package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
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

// TestGoalOfOneRound: a goal with one round left says "after 1 round".
func TestGoalOfOneRound(t *testing.T) {
	var errOut strings.Builder
	h := &headless{format: "text", out: io.Discard, err: &errOut}
	h.emit(agent.Event{Kind: agent.EvGoal, Text: "tests fail", GoalRound: 1, GoalMax: 1})
	if !strings.Contains(errOut.String(), "goal not achieved after 1 round: tests fail") {
		t.Fatalf("got %q", errOut.String())
	}
}

// TestHeadlessSummaryHasNoLineOfSpaces: the line before the summary of a
// headless run is empty, not padded with spaces.
func TestHeadlessSummaryHasNoLineOfSpaces(t *testing.T) {
	t.Setenv(brand.EnvVar("HOME"), t.TempDir())
	f, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = f
	_, err = execCmd(newRoot(), headlessArgs(t, "hello")...)
	os.Stderr = stderr
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(f.Name())
	if !strings.Contains(string(data), "\nmock/scripted  ·  in ") {
		t.Fatalf("no summary in %q", data)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" && strings.TrimSpace(line) == "" {
			t.Fatalf("a line of spaces in %q", data)
		}
	}
}
