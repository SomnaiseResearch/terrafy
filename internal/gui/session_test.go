package gui

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// TestSessionRunsATurn: the window's requests run in process; a prompt
// streams the agent's events to the window and ends with idle.
func TestSessionRunsATurn(t *testing.T) {
	t.Setenv(brand.EnvVar("HOME"), t.TempDir())
	dir := t.TempDir()
	var mu sync.Mutex
	var kinds []string
	idle := make(chan struct{}, 1)
	s, err := Start(context.Background(), app.Options{Cwd: dir, Model: "mock/scripted", Trust: true, Target: "none"}, func(data []byte) {
		var ev struct{ Kind string }
		_ = json.Unmarshal(data, &ev)
		mu.Lock()
		kinds = append(kinds, ev.Kind)
		mu.Unlock()
		if ev.Kind == "idle" {
			idle <- struct{}{}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	status, body := s.Call("GET", "/api/info", nil)
	if status != 200 || !strings.Contains(string(body), `"model":"mock/scripted"`) {
		t.Fatalf("info: %d %s", status, body)
	}
	if status, body := s.Call("POST", "/api/prompt", []byte(`{"text":"hello"}`)); status != 202 {
		t.Fatalf("prompt: %d %s", status, body)
	}
	select {
	case <-idle:
	case <-time.After(30 * time.Second):
		t.Fatal("no idle event")
	}
	mu.Lock()
	got := strings.Join(kinds, ",")
	mu.Unlock()
	// Notices may come first (a Terraform installed for the project).
	if !strings.Contains(got, "user,turnStart") || !strings.HasSuffix(got, "idle") {
		t.Errorf("events %s", got)
	}
	if status, _ := s.Call("POST", "/api/prompt", []byte(`{"text":"  "}`)); status != 400 {
		t.Errorf("an empty prompt was accepted: %d", status)
	}
	if len(s.Backlog()) == 0 {
		t.Error("no backlog for a window that reloads")
	}
}

// TestTranscript: a saved conversation comes back as turns, with the
// messages the agent added itself as notes and reminders stripped.
func TestTranscript(t *testing.T) {
	history := []llm.Message{
		llm.UserText("<system-reminder>\nnote\n</system-reminder>\n\nAdd a bucket"),
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: "Reading."}, {Kind: llm.PartToolCall, ToolCallID: "c1", ToolName: "read", ToolInput: json.RawMessage(`{"path":"main.tf"}`)}}},
		{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartToolResult, ToolCallID: "c1", Text: "resource ..."}}},
		llm.UserText("<quality-gate>\nfix this\n</quality-gate>"),
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: "Done."}}},
		llm.UserText("Thanks"),
	}
	var kinds []string
	for _, ev := range transcript(history) {
		k := ev["kind"].(string)
		if k == "user" {
			k += ":" + ev["text"].(string)
		}
		if k == "toolEnd" {
			k += ":" + ev["tool"].(string)
		}
		kinds = append(kinds, k)
	}
	want := "user:Add a bucket,text,assistantDone,toolStart,toolEnd:read,notice,text,assistantDone,turnEnd,user:Thanks,turnEnd"
	if strings.Join(kinds, ",") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(kinds, ","), want)
	}
}
