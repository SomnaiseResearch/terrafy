package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// recordingProvider answers with a fixed text and remembers the request.
type recordingProvider struct {
	answer string
	got    *llm.Request
}

func (p *recordingProvider) ID() string { return "judge" }

func (p *recordingProvider) Stream(_ context.Context, req *llm.Request, _ func(llm.Event)) (*llm.Response, error) {
	p.got = req
	return &llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: p.answer}}}}, nil
}

func TestGoalModelJudgesFromTranscript(t *testing.T) {
	judge := &recordingProvider{answer: `{"achieved": true, "reason": "the plan shows no destroys", "next": ""}`}
	a := &Agent{opts: Options{GoalProvider: judge, GoalModel: llm.ModelInfo{ID: "judge-model"}}}
	a.history = []llm.Message{
		llm.UserText("switch the queues to for_each"),
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartToolCall, ToolCallID: "c1", ToolName: "tf_plan", ToolInput: []byte(`{}`)}}},
		{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartToolResult, ToolCallID: "c1", Text: "Plan: 0 to create, 0 to destroy, 3 moved"}}},
	}
	v, err := a.checkGoal(context.Background(), &Goal{Text: "nothing is destroyed"})
	if err != nil {
		t.Fatal(err)
	}
	if !v.Achieved {
		t.Fatalf("verdict %+v", v)
	}
	req := judge.got
	if req == nil || req.Model != "judge-model" || len(req.Tools) != 0 || len(req.Messages) != 1 {
		t.Fatalf("request to the judge: %+v", req)
	}
	text := req.Messages[0].Text()
	for _, want := range []string{"<transcript>", "[tool result c1]", "3 moved", "nothing is destroyed"} {
		if !strings.Contains(text, want) {
			t.Errorf("the judge's prompt lacks %q", want)
		}
	}
}
