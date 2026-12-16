package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

func chunks(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("data: " + l + "\n\n")
	}
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

func TestStreamReasoningToolCallsAndReplay(t *testing.T) {
	var bodies []map[string]any
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path %q", r.URL.Path)
		}
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(data, &body)
		bodies = append(bodies, body)
		auth = append(auth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, chunks(
			`{"model":"deepseek-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"Need the file."}}]}`,
			`{"choices":[{"index":0,"delta":{"content":"Reading."}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read","arguments":"{\"pa"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\": \"main.tf\"}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_2","type":"function","function":{"name":"ls","arguments":""}}]}}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":50,"prompt_cache_hit_tokens":800}}`,
		))
	}))
	defer srv.Close()

	p := New(Options{ID: "deepseek", BaseURL: srv.URL + "/v1/", APIKey: "k", ReasoningEffort: true, ReplayReasoning: true})
	req := &llm.Request{
		Model:     "deepseek-flash",
		System:    []llm.SystemBlock{{Text: "Part one."}, {Text: "Part two."}},
		Messages:  []llm.Message{{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartText, Text: "Check main.tf"}}}},
		Tools:     []llm.ToolSpec{{Name: "read", Description: "Read", Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)}},
		MaxTokens: 8000,
		Effort:    "xhigh",
	}
	resp, err := p.Stream(context.Background(), req, func(llm.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StopReason != llm.StopToolUse {
		t.Errorf("stop %q", resp.StopReason)
	}
	parts := resp.Message.Parts
	if len(parts) != 4 || parts[0].Kind != llm.PartThinking || parts[0].Text != "Need the file." || parts[1].Text != "Reading." {
		t.Fatalf("parts: %+v", parts)
	}
	if parts[2].ToolName != "read" || string(parts[2].ToolInput) != `{"path": "main.tf"}` || parts[3].ToolName != "ls" || string(parts[3].ToolInput) != "{}" {
		t.Errorf("tool calls: %+v / %+v", parts[2], parts[3])
	}
	if u := resp.Usage; u.InputTokens != 200 || u.CacheReadTokens != 800 || u.OutputTokens != 50 {
		t.Errorf("usage %+v", u)
	}
	b := bodies[0]
	if auth[0] != "Bearer k" || b["stream"] != true || b["max_tokens"] != float64(8000) {
		t.Errorf("request basics: auth %q body %v", auth[0], b)
	}
	if e := b["reasoning_effort"]; e != "high" && e != "max" && e != "xhigh" {
		t.Errorf("reasoning_effort %v", e)
	}
	msgs, _ := b["messages"].([]any)
	if sys, _ := msgs[0].(map[string]any); sys["role"] != "system" || sys["content"] != "Part one.\n\nPart two." {
		t.Errorf("system message %v", msgs[0])
	}

	// The next request replays the assistant turn with its reasoning and
	// sends tool results as role "tool".
	req.Messages = append(req.Messages, resp.Message, llm.Message{Role: llm.RoleUser, Parts: []llm.Part{
		{Kind: llm.PartToolResult, ToolCallID: "call_1", Text: "resource ..."},
		{Kind: llm.PartToolResult, ToolCallID: "call_2", Text: "denied", IsError: true},
	}})
	if _, err := p.Stream(context.Background(), req, func(llm.Event) {}); err != nil {
		t.Fatal(err)
	}
	msgs, _ = bodies[1]["messages"].([]any)
	asst, _ := msgs[2].(map[string]any)
	if asst["role"] != "assistant" || asst["reasoning_content"] != "Need the file." {
		t.Errorf("assistant replay %v", asst)
	}
	if calls, _ := asst["tool_calls"].([]any); len(calls) != 2 {
		t.Errorf("tool calls replay %v", asst["tool_calls"])
	}
	tool2, _ := msgs[4].(map[string]any)
	if tool2["role"] != "tool" || tool2["tool_call_id"] != "call_2" || tool2["content"] != "ERROR: denied" {
		t.Errorf("tool result %v", tool2)
	}
}

func TestAssistantTurnWithoutReasoningStillSendsField(t *testing.T) {
	p := New(Options{ID: "deepseek", BaseURL: "http://unused", ReplayReasoning: true})
	data, err := p.BuildBody(&llm.Request{Model: "deepseek-flash", Messages: []llm.Message{
		{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartText, Text: "hi"}}},
		{Role: llm.RoleAssistant, Parts: []llm.Part{
			{Kind: llm.PartThinking, Text: "claude thoughts", Signature: "s", Origin: "anthropic/claude-opus-5-5"},
			{Kind: llm.PartToolCall, ToolCallID: "c", ToolName: "ls"},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if !strings.Contains(s, `"reasoning_content":""`) {
		t.Errorf("empty reasoning_content not sent: %s", s)
	}
	if strings.Contains(s, "claude thoughts") {
		t.Errorf("Claude thinking leaked into another provider: %s", s)
	}
}

func TestHTTPErrorsAreReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"The reasoning_content in the thinking mode must be passed back to the API.","type":"invalid_request_error"}}`)
	}))
	defer srv.Close()
	p := New(Options{ID: "deepseek", BaseURL: srv.URL})
	_, err := p.Stream(context.Background(), &llm.Request{Model: "deepseek-flash", Messages: []llm.Message{{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartText, Text: "hi"}}}}}, func(llm.Event) {})
	apiErr, ok := err.(*llm.APIError)
	if !ok || apiErr.Status != 400 || apiErr.Retryable || !strings.Contains(apiErr.Message, "reasoning_content") {
		t.Fatalf("error %#v", err)
	}
}

// TestImagesUseTheArrayForm: a user message with an image is sent as text
// plus an image_url data URL; one without stays a plain string.
func TestImagesUseTheArrayForm(t *testing.T) {
	p := New(Options{ID: "deepseek", BaseURL: "http://unused"})
	data, err := p.BuildBody(&llm.Request{Model: "deepseek-flash", Messages: []llm.Message{
		{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartText, Text: "hi"}}},
		{Role: llm.RoleAssistant, Parts: []llm.Part{{Kind: llm.PartText, Text: "hello"}}},
		{Role: llm.RoleUser, Parts: []llm.Part{
			{Kind: llm.PartText, Text: "what does this diagram show?"},
			{Kind: llm.PartImage, MediaType: "image/png", Data: []byte("png bytes")},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	if s, ok := body.Messages[0]["content"].(string); !ok || s != "hi" {
		t.Errorf("a text message changed form: %v", body.Messages[0]["content"])
	}
	parts, ok := body.Messages[2]["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("image message content: %v", body.Messages[2]["content"])
	}
	img, _ := parts[1].(map[string]any)
	url, _ := img["image_url"].(map[string]any)
	if img["type"] != "image_url" || url["url"] != "data:image/png;base64,cG5nIGJ5dGVz" {
		t.Errorf("image part %v", img)
	}
	if txt, _ := parts[0].(map[string]any); txt["text"] != "what does this diagram show?" {
		t.Errorf("text part %v", parts[0])
	}
}

// TestBrokenToolCallsAreRepaired: a raw newline inside the arguments and
// a tool call written as text both arrive as valid calls.
func TestBrokenToolCallsAreRepaired(t *testing.T) {
	serve := func(events ...string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, chunks(events...))
		}))
	}
	req := &llm.Request{
		Model:    "local",
		Messages: []llm.Message{{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartText, Text: "write it"}}}},
		Tools:    []llm.ToolSpec{{Name: "write", Description: "Write", Schema: json.RawMessage(`{"type":"object"}`)}},
	}
	// The arguments hold a literal newline, as some local models send them.
	raw := srvArgs("{\"path\": \"main.tf\", \"content\": \"a\nb\",}")
	srv := serve(`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"write","arguments":`+raw+`}}]}}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
	defer srv.Close()
	resp, err := New(Options{ID: "ollama", BaseURL: srv.URL + "/v1"}).Stream(context.Background(), req, func(llm.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	calls := resp.Message.ToolCalls()
	if len(calls) != 1 || string(calls[0].ToolInput) != `{"path": "main.tf", "content": "a\nb"}` {
		t.Fatalf("calls %+v", calls)
	}

	srv2 := serve(`{"choices":[{"index":0,"delta":{"content":"Writing.\n<tool_call>\n{\"name\": \"write\", \"arguments\": {\"path\": \"x.tf\"}}\n</tool_call>"}}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
	defer srv2.Close()
	resp, err = New(Options{ID: "vllm", BaseURL: srv2.URL + "/v1"}).Stream(context.Background(), req, func(llm.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	calls = resp.Message.ToolCalls()
	if len(calls) != 1 || calls[0].ToolName != "write" || string(calls[0].ToolInput) != `{"path": "x.tf"}` || resp.StopReason != llm.StopToolUse {
		t.Fatalf("text call not taken: %+v stop %v", calls, resp.StopReason)
	}
	if txt := resp.Message.Text(); txt != "Writing." {
		t.Fatalf("text %q", txt)
	}
}

// srvArgs encodes s as the JSON string of a streamed arguments field.
func srvArgs(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
