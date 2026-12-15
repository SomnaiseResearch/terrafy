package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// sse renders server-sent events the way the Messages API streams them.
func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		var head struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(e), &head)
		b.WriteString("event: " + head.Type + "\ndata: " + e + "\n\n")
	}
	return b.String()
}

type capture struct {
	mu      sync.Mutex
	path    string
	headers http.Header
	body    map[string]any
}

func fakeAPI(t *testing.T, stream string) (*httptest.Server, *capture) {
	t.Helper()
	c := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.path = r.URL.Path
		c.headers = r.Header.Clone()
		if err := json.Unmarshal(data, &c.body); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		c.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stream)
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func TestStreamRequestShapeAndToolCall(t *testing.T) {
	stream := sse(
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":120,"output_tokens":1,"cache_read_input_tokens":900,"cache_creation_input_tokens":40}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Check the bucket first."}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-abc"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Reading main.tf."}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"read","input":{}}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\": \"ma"}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"in.tf\"}"}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":37}}`,
		`{"type":"message_stop"}`,
	)
	srv, got := fakeAPI(t, stream)
	p := New(Options{APIKey: "test-key", BaseURL: srv.URL, Fallbacks: true})
	req := &llm.Request{
		Model:        "claude-opus-5-5",
		System:       []llm.SystemBlock{{Text: "You are Terrafy.", Cache: true}, {Text: "Project notes."}},
		Messages:     []llm.Message{{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartText, Text: "Is the bucket encrypted?"}}}},
		Tools:        []llm.ToolSpec{{Name: "read", Description: "Read a file", Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)}},
		MaxTokens:    64000,
		Effort:       "high",
		ShowThinking: true,
	}
	var events []llm.Event
	resp, err := p.Stream(context.Background(), req, func(e llm.Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}

	// Request.
	got.mu.Lock()
	defer got.mu.Unlock()
	if got.path != "/v1/messages" {
		t.Errorf("path %q", got.path)
	}
	beta := strings.Join(got.headers.Values("Anthropic-Beta"), ",")
	for _, want := range []string{"thinking-binding-controls-2026-08-01", "server-side-fallback-2026-07-01"} {
		if !strings.Contains(beta, want) {
			t.Errorf("anthropic-beta %q lacks %s", beta, want)
		}
	}
	// SDK v2 sends the API key as a bearer token.
	if got.headers.Get("Authorization") != "Bearer test-key" {
		t.Errorf("the API key is not sent as Authorization: Bearer")
	}
	b := got.body
	if b["model"] != "claude-opus-5-5" || b["max_tokens"] != float64(64000) || b["stream"] != true {
		t.Errorf("model/max_tokens/stream: %v %v %v", b["model"], b["max_tokens"], b["stream"])
	}
	thinking, _ := b["thinking"].(map[string]any)
	binding, _ := thinking["block_binding"].(map[string]any)
	if thinking["type"] != "adaptive" || thinking["display"] != "summarized" || binding["prefix_mismatch_behavior"] != "drop_block" {
		t.Errorf("thinking config: %v", thinking)
	}
	if oc, _ := b["output_config"].(map[string]any); oc["effort"] != "high" {
		t.Errorf("output_config: %v", b["output_config"])
	}
	if b["fallbacks"] != "default" {
		t.Errorf("fallbacks: %v", b["fallbacks"])
	}
	if cc, _ := b["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Errorf("top-level cache_control: %v", b["cache_control"])
	}
	system, _ := b["system"].([]any)
	if len(system) != 2 {
		t.Fatalf("system blocks: %v", b["system"])
	}
	if s0, _ := system[0].(map[string]any); s0["cache_control"] == nil {
		t.Errorf("first system block is not cached: %v", s0)
	}
	if s1, _ := system[1].(map[string]any); s1["cache_control"] != nil {
		t.Errorf("second system block is cached: %v", s1)
	}
	tools, _ := b["tools"].([]any)
	tool, _ := tools[0].(map[string]any)
	schema, _ := tool["input_schema"].(map[string]any)
	if tool["eager_input_streaming"] != true || schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Errorf("tool: %v", tool)
	}
	for _, forbidden := range []string{"temperature", "top_p", "top_k", "tool_choice"} {
		if _, ok := b[forbidden]; ok {
			t.Errorf("request sets %s", forbidden)
		}
	}

	// Response.
	if resp.StopReason != llm.StopToolUse {
		t.Errorf("stop reason %q", resp.StopReason)
	}
	parts := resp.Message.Parts
	if len(parts) != 3 {
		t.Fatalf("parts: %+v", parts)
	}
	if parts[0].Kind != llm.PartThinking || parts[0].Signature != "sig-abc" || parts[0].Origin != "anthropic/claude-opus-5-5" {
		t.Errorf("thinking part: %+v", parts[0])
	}
	if parts[1].Kind != llm.PartText || parts[1].Text != "Reading main.tf." {
		t.Errorf("text part: %+v", parts[1])
	}
	if parts[2].Kind != llm.PartToolCall || parts[2].ToolName != "read" || string(parts[2].ToolInput) != `{"path": "main.tf"}` {
		t.Errorf("tool call: %+v %s", parts[2], parts[2].ToolInput)
	}
	u := resp.Usage
	if u.InputTokens != 120 || u.OutputTokens != 37 || u.CacheReadTokens != 900 || u.CacheWriteTokens != 40 {
		t.Errorf("usage: %+v", u)
	}
	seen := map[llm.EventKind]bool{}
	for _, e := range events {
		seen[e.Kind] = true
	}
	for _, want := range []llm.EventKind{llm.EventThinkingDelta, llm.EventTextDelta, llm.EventToolCallStart, llm.EventToolCallDelta, llm.EventToolCallEnd, llm.EventUsage} {
		if !seen[want] {
			t.Errorf("no event of kind %d", want)
		}
	}
}

func TestReplayKeepsOnlyClaudeThinking(t *testing.T) {
	msgs := convertMessages([]llm.Message{
		{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartText, Text: "hi"}}},
		{Role: llm.RoleAssistant, Parts: []llm.Part{
			{Kind: llm.PartThinking, Text: "deepseek reasoning", Origin: "deepseek/deepseek-flash"},
			{Kind: llm.PartThinking, Text: "claude reasoning", Signature: "sig", Origin: "anthropic/claude-opus-5-5"},
			{Kind: llm.PartToolCall, ToolCallID: "t1", ToolName: "ls", ToolInput: json.RawMessage(`{}`)},
		}},
		{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartToolResult, ToolCallID: "t1", Text: ""}}},
	})
	data, _ := json.Marshal(msgs)
	s := string(data)
	if strings.Contains(s, "deepseek reasoning") {
		t.Error("foreign reasoning was replayed to Claude")
	}
	if !strings.Contains(s, `"signature":"sig"`) || !strings.Contains(s, "claude reasoning") {
		t.Errorf("Claude thinking block missing: %s", s)
	}
	if !strings.Contains(s, "(no output)") {
		t.Errorf("empty tool result not filled: %s", s)
	}
}

func TestErrorsAreWrapped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
	}))
	defer srv.Close()
	p := New(Options{APIKey: "bad", BaseURL: srv.URL})
	_, err := p.Stream(context.Background(), &llm.Request{Model: "claude-opus-5-5", Messages: []llm.Message{{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartText, Text: "hi"}}}}}, func(llm.Event) {})
	var apiErr *llm.APIError
	if err == nil || !asAPIError(err, &apiErr) || apiErr.Status != 401 || apiErr.Retryable || !strings.Contains(apiErr.Message, "ant auth login") {
		t.Fatalf("error: %#v", err)
	}
}

func asAPIError(err error, target **llm.APIError) bool {
	e, ok := err.(*llm.APIError)
	if ok {
		*target = e
	}
	return ok
}

// TestImagesBecomeImageBlocks: an attached image goes to Claude as a base64
// image block next to the text.
func TestImagesBecomeImageBlocks(t *testing.T) {
	msgs := convertMessages([]llm.Message{{Role: llm.RoleUser, Parts: []llm.Part{
		{Kind: llm.PartText, Text: "turn this diagram into Terraform"},
		{Kind: llm.PartImage, MediaType: "image/png", Data: []byte("png bytes")},
	}}})
	data, _ := json.Marshal(msgs)
	s := string(data)
	for _, want := range []string{`"type":"image"`, `"media_type":"image/png"`, `"data":"cG5nIGJ5dGVz"`, "turn this diagram"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %s in %s", want, s)
		}
	}
}
