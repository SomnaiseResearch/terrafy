package tui

import (
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestLiveViewHidesInitBoilerplate: terraform init explains itself to
// people running it by hand; in the live view that read like
// instructions to the user.
func TestLiveViewHidesInitBoilerplate(t *testing.T) {
	for _, l := range []string{"To calculate additional checksums for another platform, run:", "  terraform providers lock -platform=linux_amd64",
		"(where linux_amd64 is the platform to generate)", "│ Warning: Incomplete lock file information for providers"} {
		if !initNoise(l) {
			t.Errorf("shown: %q", l)
		}
	}
	for _, l := range []string{"- Installing hashicorp/aws v6.75.0...", "Terraform has been successfully initialized!", "│ Error: Unsupported argument"} {
		if initNoise(l) {
			t.Errorf("hidden: %q", l)
		}
	}
}

// TestAnsweredQuestionPrintsOnce: the question and the answer are the
// record of an ask_user call; its tool line repeated them below.
func TestAnsweredQuestionPrintsOnce(t *testing.T) {
	m := model{tools: map[string]*toolView{"q": {id: "q", name: "ask_user"}}, order: []string{"q"}, width: 100}
	tm, _ := m.handleEvent(agent.Event{Kind: agent.EvToolEnd, CallID: "q", ToolName: "ask_user", Result: &tools.Result{Content: "eu-central-1"}})
	if out := tm.(model).outbox; len(out) > 0 {
		t.Fatalf("printed %q", out)
	}
	m = model{tools: map[string]*toolView{"l": {id: "l", name: "ls"}}, order: []string{"l"}, width: 100}
	tm, _ = m.handleEvent(agent.Event{Kind: agent.EvToolEnd, CallID: "l", ToolName: "ls", Result: &tools.Result{Summary: "Listed . (0 entries)"}})
	if len(tm.(model).outbox) == 0 {
		t.Fatal("another tool printed nothing")
	}
}
