package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/SomnaiseResearch/terra/internal/agent"
	"github.com/SomnaiseResearch/terra/internal/tools"
)

// Bubble Tea copies the model on every update. Streaming many deltas
// through copies used to panic: a strings.Builder must not be copied after
// a write.
func TestStreamingDeltasSurviveModelCopies(t *testing.T) {
	var tm tea.Model = model{streaming: &strings.Builder{}, thinking: &strings.Builder{}, tools: map[string]*toolView{}, width: 100}
	for _, txt := range []string{"plan ", "the ", "change"} {
		tm, _ = tm.(model).handleEvent(agent.Event{Kind: agent.EvThinkingDelta, Text: txt})
		tm, _ = tm.(model).handleEvent(agent.Event{Kind: agent.EvTextDelta, Text: txt})
	}
	m := tm.(model)
	if m.thinking.String() != "plan the change" || m.streaming.String() != "plan the change" {
		t.Fatalf("thinking %q, streaming %q", m.thinking.String(), m.streaming.String())
	}
}

func TestToolErrorShownOnce(t *testing.T) {
	msg := "plan failed:\n\nPlanning failed. Terraform encountered an error while generating this plan.\n\nError: No valid credential sources found"
	out := renderToolEnd(agent.Event{Kind: agent.EvToolEnd, ToolName: "tf_plan", Result: tools.Errorf("%s", msg)}, 120, 0)
	if n := strings.Count(out, "Planning failed"); n != 1 {
		t.Fatalf("the error text appears %d times:\n%s", n, out)
	}
}
