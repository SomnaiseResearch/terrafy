package agent

import (
	"context"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/llm/mock"
	"github.com/SomnaiseResearch/terrafy/internal/permission"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func newTestAgent(t *testing.T, turns ...mock.Turn) (*Agent, *mock.Provider, string, *[]Event) {
	t.Helper()
	dir := t.TempDir()
	p := mock.New(turns...)
	perms, err := permission.New(permission.Config{Mode: permission.ModeAuto, Root: dir, ProtectedPaths: []string{"**/*.tfstate"}})
	if err != nil {
		t.Fatal(err)
	}
	env := &tools.Env{
		Root: dir, WorkDir: dir,
		Files: tools.NewFileTracker(), Checkpoints: tools.NewCheckpoints(), Todos: &tools.TodoList{},
		OutputLimit: 30000,
	}
	var events []Event
	a := New(Options{
		Provider: p,
		Model:    llm.ModelInfo{ID: "scripted", ContextWindow: 100000},
		Tools:    tools.NewRegistry(tools.ReadTool{}, tools.WriteTool{}, tools.EditTool{}, tools.BashTool{}),
		Perms:    perms,
		Env:      env,
	}, func(e Event) { events = append(events, e) })
	a.opts.Tools.Add(a.ContextTool())
	return a, p, dir, &events
}

func TestToolLoopReadsAndAnswers(t *testing.T) {
	a, p, dir, _ := newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "read", Input: map[string]any{"path": "main.tf"}}}},
		mock.Turn{Text: "The file defines a bucket."},
	)
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("resource \"aws_s3_bucket\" \"b\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Run(context.Background(), "what is in main.tf?"); err != nil {
		t.Fatal(err)
	}
	h := a.History()
	if len(h) != 4 {
		t.Fatalf("history has %d messages, want 4", len(h))
	}
	res := h[2].Parts[0]
	if res.Kind != llm.PartToolResult || !strings.Contains(res.Text, "aws_s3_bucket") {
		t.Fatalf("unexpected tool result: %+v", res)
	}
	if last := h[2].Parts[len(h[2].Parts)-1]; !strings.HasPrefix(last.Text, "["+brand.Binary+"] turn") {
		t.Fatalf("missing context meter, got %q", last.Text)
	}
	if len(p.Requests) != 2 {
		t.Fatalf("made %d requests, want 2", len(p.Requests))
	}
}

func TestForbiddenApplyIsRefused(t *testing.T) {
	a, _, _, _ := newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "bash", Input: map[string]any{"command": "terraform apply -auto-approve"}}}},
		mock.Turn{Text: "ok"},
	)
	if err := a.Run(context.Background(), "apply it"); err != nil {
		t.Fatal(err)
	}
	res := a.History()[2].Parts[0]
	if !res.IsError || !strings.Contains(res.Text, "Not allowed") {
		t.Fatalf("apply was not refused: %+v", res)
	}
}

func TestContextPrune(t *testing.T) {
	a, _, dir, _ := newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "read", Input: map[string]any{"path": "big.tf"}}}},
		mock.Turn{Calls: []mock.Call{{Name: "context", Input: map[string]any{"op": "prune", "messages": []int{2}, "note": "big.tf has 400 variables"}}}},
		mock.Turn{Text: "done"},
	)
	big := strings.Repeat("variable \"x\" {}\n", 400)
	if err := os.WriteFile(filepath.Join(dir, "big.tf"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Run(context.Background(), "look at big.tf"); err != nil {
		t.Fatal(err)
	}
	h := a.History()
	part := h[2].Parts[0]
	if !strings.HasPrefix(part.Text, "[pruned: big.tf has 400 variables") || !strings.Contains(part.Text, "op=recall id="+part.ToolCallID) {
		t.Fatalf("prune not applied, got %q", part.Text)
	}
	if part.ToolCallID != h[1].Parts[0].ToolCallID {
		t.Fatal("tool call pairing broken")
	}
	// Nothing is lost: the original output can be recalled.
	orig, err := a.Recall(part.ToolCallID)
	if err != nil || !strings.Contains(orig, "variable") || len(orig) < len(big)/2 {
		t.Fatalf("recall: %v, %d bytes", err, len(orig))
	}
	if _, err := a.Recall("nope"); err == nil {
		t.Fatal("recall of an unknown id succeeded")
	}
}

func TestContextSummarize(t *testing.T) {
	a, p, dir, _ := newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "read", Input: map[string]any{"path": "a.tf"}}}},
		mock.Turn{Calls: []mock.Call{{Name: "context", Input: map[string]any{"op": "summarize", "from": 1, "to": 2, "summary": "a.tf is empty"}}}},
		mock.Turn{Text: "done"},
	)
	_ = os.WriteFile(filepath.Join(dir, "a.tf"), []byte("# empty\n"), 0o644)
	if err := a.Run(context.Background(), "check a.tf"); err != nil {
		t.Fatal(err)
	}
	// The request after the edit must have valid structure.
	req := p.Requests[len(p.Requests)-1]
	for i, m := range req.Messages {
		if i > 0 && m.Role == req.Messages[i-1].Role {
			t.Fatalf("roles do not alternate at %d", i)
		}
	}
	joined := ""
	for _, m := range req.Messages {
		joined += m.Text()
	}
	if !strings.Contains(joined, `<context-summary id="summary-1">`) || !strings.Contains(joined, "a.tf is empty") {
		t.Fatal("summary missing from the next request")
	}
	orig, err := a.Recall("summary-1")
	if err != nil || !strings.Contains(orig, "[tool call") || !strings.Contains(orig, "a.tf") {
		t.Fatalf("recall of the summarized messages: %v %q", err, orig)
	}
}

type failingGate struct{ calls int }

func (g *failingGate) Check(ctx context.Context, changed []string, emit func(Event)) (string, bool) {
	g.calls++
	if g.calls == 1 {
		return "main.tf: missing required argument", false
	}
	return "all checks passed", true
}

func TestGateSendsAgentBack(t *testing.T) {
	a, _, _, _ := newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "write", Input: map[string]any{"path": "main.tf", "content": "resource \"x\" \"y\" {}\n"}}}},
		mock.Turn{Text: "written"},
		mock.Turn{Text: "fixed"},
	)
	g := &failingGate{}
	a.opts.Gate = g
	if err := a.Run(context.Background(), "write main.tf"); err != nil {
		t.Fatal(err)
	}
	// The answer after the report changed nothing: the failing file is
	// checked again (and passes the second time).
	if g.calls != 2 {
		t.Fatalf("gate ran %d times, want 2 (the failing file is checked again)", g.calls)
	}
	h := a.History()
	found := false
	for _, m := range h {
		if strings.Contains(m.Text(), "<quality-gate>") {
			found = true
		}
	}
	if !found {
		t.Fatal("gate report was not sent to the model")
	}
}

func TestSanitizeAddsMissingResults(t *testing.T) {
	h := []llm.Message{
		llm.UserText("hi"),
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartToolCall, ToolCallID: "c1", ToolName: "read"}}},
	}
	out := sanitize(h)
	if len(out) != 3 || out[2].Parts[0].ToolCallID != "c1" {
		t.Fatalf("sanitize did not add the missing result: %+v", out)
	}
}

func TestCompactSharesTheCachedPrefix(t *testing.T) {
	a, p, _, _ := newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "read", Input: map[string]any{"path": "main.tf"}}}},
		mock.Turn{Text: "The file defines a bucket."},
		mock.Turn{Text: "Summary: main.tf defines a bucket."},
	)
	if err := a.Run(context.Background(), "What is in main.tf?"); err != nil {
		t.Fatal(err)
	}
	if err := a.Compact(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	reqs := p.Requests
	main, compact := reqs[len(reqs)-2], reqs[len(reqs)-1]
	if len(compact.Tools) == 0 || len(compact.Tools) != len(main.Tools) {
		t.Errorf("compaction request has %d tools, the main loop %d", len(compact.Tools), len(main.Tools))
	}
	if compact.Effort != main.Effort || compact.ShowThinking != main.ShowThinking || compact.Model != main.Model {
		t.Errorf("compaction changes effort, display or model: %+v vs %+v", compact, main)
	}
	h := a.History()
	if len(h) != 1 || !strings.Contains(h[0].Text(), "main.tf defines a bucket") {
		t.Errorf("history after compaction: %+v", h)
	}
}

func TestGoalKeepsWorkingUntilAchieved(t *testing.T) {
	a, p, _, events := newTestAgent(t,
		mock.Turn{Text: "I wrote the bucket."},
		mock.Turn{Text: `{"achieved": false, "reason": "validate was never run", "next": "run terraform validate"}`},
		mock.Turn{Text: "Validated, it passes."},
		mock.Turn{Text: "```json\n{\"achieved\": true, \"reason\": \"validate passed\", \"next\": \"\"}\n```"},
	)
	a.SetGoal("A validated S3 bucket", 3)
	if err := a.Run(context.Background(), "Create the bucket"); err != nil {
		t.Fatal(err)
	}
	var verdicts []Event
	for _, e := range *events {
		if e.Kind == EvGoal {
			verdicts = append(verdicts, e)
		}
	}
	if len(verdicts) != 2 || verdicts[0].GoalAchieved || !verdicts[1].GoalAchieved || verdicts[0].GoalNext != "run terraform validate" {
		t.Fatalf("goal events: %+v", verdicts)
	}
	if a.CurrentGoal() != nil {
		t.Error("goal still active after it was achieved")
	}
	found := false
	for _, m := range a.History() {
		if strings.Contains(m.Text(), "validate was never run") {
			found = true
		}
		if strings.Contains(m.Text(), "<goal-check>") {
			t.Error("the goal check prompt leaked into the history")
		}
	}
	if !found {
		t.Error("the reviewer's reason was not sent back to the agent")
	}
	if len(p.Requests) != 4 {
		t.Errorf("requests: %d", len(p.Requests))
	}
}

func TestGoalStopsAfterBudget(t *testing.T) {
	a, _, _, events := newTestAgent(t,
		mock.Turn{Text: "attempt 1"},
		mock.Turn{Text: `{"achieved": false, "reason": "not yet"}`},
		mock.Turn{Text: "attempt 2"},
		mock.Turn{Text: "no json at all"},
	)
	a.SetGoal("impossible", 1)
	if err := a.Run(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range *events {
		if e.Kind == EvGoal {
			n++
			if e.GoalAchieved {
				t.Error("an unreadable verdict counted as achieved")
			}
		}
	}
	if n != 2 || a.CurrentGoal() != nil {
		t.Fatalf("goal checks %d, goal %+v", n, a.CurrentGoal())
	}
}

// recordingGate fails a fixed number of times and records what it checked.
type recordingGate struct {
	fails   int
	checked [][]string
}

func (g *recordingGate) Check(ctx context.Context, changed []string, emit func(Event)) (string, bool) {
	g.checked = append(g.checked, append([]string(nil), changed...))
	if len(g.checked) <= g.fails {
		return "main.tf: MUST FIX", false
	}
	return "all checks passed", true
}

// TestGateKeepsFailingFiles: a fix in another file does not make the
// findings of the failing file disappear from the next check.
func TestGateKeepsFailingFiles(t *testing.T) {
	a, _, dir, _ := newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "write", Input: map[string]any{"path": "main.tf", "content": "resource \"x\" \"y\" {}\n"}}}},
		mock.Turn{Text: "written"},
		mock.Turn{Calls: []mock.Call{{Name: "write", Input: map[string]any{"path": "fix.tf", "content": "locals {}\n"}}}},
		mock.Turn{Text: "fixed"},
	)
	g := &recordingGate{fails: 1}
	a.opts.Gate = g
	if err := a.Run(context.Background(), "write main.tf"); err != nil {
		t.Fatal(err)
	}
	if len(g.checked) != 2 {
		t.Fatalf("gate ran %d times, want 2", len(g.checked))
	}
	if !slices.Contains(g.checked[1], filepath.Join(dir, "main.tf")) || !slices.Contains(g.checked[1], filepath.Join(dir, "fix.tf")) {
		t.Fatalf("second check covered %v, want main.tf and fix.tf", g.checked[1])
	}
}

// TestGateSeesShellWrites: a .tf file written by a shell command is
// checked like one written with the write tool.
func TestGateSeesShellWrites(t *testing.T) {
	a, _, dir, _ := newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "bash", Input: map[string]any{"command": "printf 'locals {}\\n' > net.tf"}}}},
		mock.Turn{Text: "done"},
	)
	g := &recordingGate{}
	a.opts.Gate = g
	if err := a.Run(context.Background(), "add net.tf"); err != nil {
		t.Fatal(err)
	}
	if len(g.checked) != 1 || !slices.Contains(g.checked[0], filepath.Join(dir, "net.tf")) {
		t.Fatalf("gate checks %v, want net.tf written by the shell", g.checked)
	}
}

// TestGateWarnsWhenRoundsRunOut: findings left after the last round are
// not passed over in silence.
func TestGateWarnsWhenRoundsRunOut(t *testing.T) {
	turns := []mock.Turn{{Calls: []mock.Call{{Name: "write", Input: map[string]any{"path": "main.tf", "content": "resource \"x\" \"y\" {}\n"}}}}}
	for i := 0; i < 4; i++ {
		turns = append(turns, mock.Turn{Text: "trying"})
	}
	a, _, _, events := newTestAgent(t, turns...)
	g := &recordingGate{fails: 99}
	a.opts.Gate = g
	if err := a.Run(context.Background(), "write main.tf"); err != nil {
		t.Fatal(err)
	}
	if len(g.checked) != a.opts.GateRounds {
		t.Fatalf("gate ran %d times, want %d", len(g.checked), a.opts.GateRounds)
	}
	warned := false
	for _, e := range *events {
		if e.Kind == EvNotice && strings.Contains(e.Text, "still had blocking findings") {
			warned = true
		}
	}
	if !warned {
		t.Fatal("no warning about the findings left after the last round")
	}
}

// relayGate passes, with a note the user must hear.
type relayGate struct{ calls int }

func (g *relayGate) Check(ctx context.Context, changed []string, emit func(Event)) (string, bool) {
	g.calls++
	return "Module . (main.tf):\n  note: structure: a suggestion\n  " + GateRelayMark + "iam: S3 may not invoke the function, so the apply fails\n", true
}

// TestPassingGateRelaysNotesOnce: a passing gate's notes for the user go
// to the model once, as one more step; plain notes do not.
func TestPassingGateRelaysNotesOnce(t *testing.T) {
	a, p, _, _ := newTestAgent(t,
		mock.Turn{Calls: []mock.Call{{Name: "write", Input: map[string]any{"path": "main.tf", "content": "resource \"x\" \"y\" {}\n"}}}},
		mock.Turn{Text: "written"},
		mock.Turn{Text: "Note: the S3 notification will fail at apply."},
	)
	g := &relayGate{}
	a.opts.Gate = g
	if err := a.Run(context.Background(), "write main.tf"); err != nil {
		t.Fatal(err)
	}
	if g.calls != 1 || len(p.Requests) != 3 {
		t.Fatalf("gate ran %d times, %d requests", g.calls, len(p.Requests))
	}
	last := p.Requests[2].Messages[len(p.Requests[2].Messages)-1].Text()
	if !strings.Contains(last, "- iam: S3 may not invoke the function, so the apply fails") || strings.Contains(last, "a suggestion") ||
		!strings.Contains(last, "Tell the user about them") {
		t.Fatalf("relayed:\n%s", last)
	}
}
