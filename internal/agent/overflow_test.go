package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/llm/mock"
)

// overflowOnce fails the first request with a context window error, then
// answers through the scripted provider.
type overflowOnce struct {
	*mock.Provider
	failed bool
	sizes  []int
}

func (o *overflowOnce) Stream(ctx context.Context, req *llm.Request, on func(llm.Event)) (*llm.Response, error) {
	o.sizes = append(o.sizes, estimateAll(req.Messages))
	if !o.failed {
		o.failed = true
		return nil, &llm.APIError{Provider: "test", Status: 400, Message: "This model's maximum context length is 131072 tokens"}
	}
	return o.Provider.Stream(ctx, req, on)
}

// TestOverflowShrinksAndRetries: a request that does not fit is sent again
// with the largest tool outputs archived, and they can be recalled.
func TestOverflowShrinksAndRetries(t *testing.T) {
	a, _, _, _ := newTestAgent(t)
	p := &overflowOnce{Provider: mock.New(mock.Turn{Text: "done"})}
	a.opts.Provider = p
	// The window claims room, the server disagrees (a wrong catalog entry,
	// a proxy with a smaller limit): the request itself overflows.
	a.opts.Model.ContextWindow = 1000000
	big := strings.Repeat("x", 400000)
	a.SetHistory([]llm.Message{
		llm.UserText("read the plan"),
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartToolCall, ToolCallID: "c1", ToolName: "read"}}},
		{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartToolResult, ToolCallID: "c1", ToolName: "read", Text: big}}},
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: "read it"}}},
	})
	if err := a.Run(context.Background(), "go on"); err != nil {
		t.Fatalf("run failed after the overflow: %v", err)
	}
	if len(p.sizes) != 2 || p.sizes[1] > p.sizes[0]/2 {
		t.Fatalf("request sizes %v: the retry was not smaller", p.sizes)
	}
	found := false
	for k := range a.archive {
		if strings.HasPrefix(k, "overflow-") {
			if got, err := a.Recall(k); err == nil && len(got) > 1000 {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("the archived output cannot be recalled")
	}
}

// TestCompactionSeesNewToolResults: the trigger counts what was added
// since the last request, not only that request's size.
func TestCompactionSeesNewToolResults(t *testing.T) {
	a, _, _, _ := newTestAgent(t)
	a.opts.Model.ContextWindow = 100000
	a.SetHistory([]llm.Message{llm.UserText("a"), {Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: "b"}}}, llm.UserText("c"), {Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: "d"}}}})
	a.mu.Lock()
	a.lastCtx, a.ctxMsgs = 10000, 4
	a.history = append(a.history, llm.Message{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartToolResult, ToolCallID: "x", Text: strings.Repeat("y", 360000)}}})
	est := a.contextEstimate()
	a.mu.Unlock()
	if est < 90000 {
		t.Fatalf("estimate %d ignores the new tool result", est)
	}
}

// TestCompactionSurvivesOverflow: when the history is too large even to
// summarize, the summary request is sent again with tool outputs cut.
func TestCompactionSurvivesOverflow(t *testing.T) {
	a, _, _, _ := newTestAgent(t)
	p := &overflowOnce{Provider: mock.New(mock.Turn{Text: "Summary: the plan was read."}, mock.Turn{Text: "done"})}
	a.opts.Provider = p
	big := strings.Repeat("x", 400000)
	a.SetHistory([]llm.Message{
		llm.UserText("read the plan"),
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartToolCall, ToolCallID: "c1", ToolName: "read"}}},
		{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartToolResult, ToolCallID: "c1", ToolName: "read", Text: big}}},
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: "read it"}}},
	})
	if err := a.Run(context.Background(), "go on"); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if len(p.sizes) < 2 || p.sizes[1] > p.sizes[0]/2 {
		t.Fatalf("request sizes %v", p.sizes)
	}
	if h := a.History(); !strings.Contains(h[0].Text(), "the plan was read") {
		t.Fatalf("the history was not compacted: %q", h[0].Text())
	}
}

// TestArchiveKeysStayUnique: servers that send no tool call ids reuse
// call_0; a second prune must not overwrite the first archive entry, and
// overlapping summaries are refused.
func TestArchiveKeysStayUnique(t *testing.T) {
	a, _, _, _ := newTestAgent(t)
	a.mu.Lock()
	first := a.archiveLocked("call_0", "first output")
	second := a.archiveLocked("call_0", "second output")
	a.mu.Unlock()
	if first == second {
		t.Fatalf("both outputs archived under %q", first)
	}
	if got, _ := a.Recall(first); got != "first output" {
		t.Fatalf("recall %s = %q", first, got)
	}
	h := []llm.Message{llm.UserText("0")}
	for i := 1; i < 10; i++ {
		role := llm.RoleAssistant
		if i%2 == 0 {
			role = llm.RoleUser
		}
		h = append(h, llm.Message{Role: role, Parts: []llm.Part{{Kind: llm.PartText, Text: "m"}}})
	}
	a.SetHistory(h)
	if _, err := a.QueueEdit(ContextEdit{Op: "summarize", From: 2, To: 5, Summary: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.QueueEdit(ContextEdit{Op: "summarize", From: 4, To: 7, Summary: "b"}); err == nil {
		t.Fatal("an overlapping summary was queued")
	}
}
