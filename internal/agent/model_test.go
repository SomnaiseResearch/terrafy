package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestModelProviders(t *testing.T) {
	for _, k := range []string{"TERRA_BASE_URL", "TERRA_PROVIDER", "TERRA_MODEL", "TERRA_API_FORMAT", "TERRA_API_KEY"} {
		t.Setenv(k, "")
	}
	t.Setenv("OPENAI_API_KEY", "openai-demo")
	t.Setenv("ANTHROPIC_API_KEY", "anthropic-demo")
	t.Setenv("DEEPSEEK_API_KEY", "deepseek-demo")
	if c := ForProvider("deepseek"); c.Key != "deepseek-demo" || c.Model != "deepseek-flash" || c.BaseURL != "https://api.deepseek.com" {
		t.Fatal("wrong DeepSeek configuration")
	}
	if c := ForProvider("anthropic"); c.Key != "anthropic-demo" || c.Format != "anthropic" {
		t.Fatal("wrong Anthropic configuration")
	}
	t.Setenv("TERRA_BASE_URL", "http://127.0.0.1:8123/v1")
	t.Setenv("TERRA_MODEL", "local")
	if c := FromEnv(); c.Key != "" || c.Ready() != nil {
		t.Fatal("custom endpoint inherited a key")
	}
}

func TestMessagesProtocol(t *testing.T) {
	round := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "demo" || r.Header.Get("Authorization") != "" {
			t.Error("wrong wire format")
		}
		var input struct {
			System   string
			Messages []struct {
				Role    string
				Content []map[string]any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.System != "system" {
			t.Error("system instructions missing")
		}
		if round == 0 {
			w.Write([]byte(`{"content":[{"type":"tool_use","id":"a","name":"read","input":{"path":"main.tf"}},{"type":"tool_use","id":"b","name":"list","input":{}}],"usage":{"input_tokens":10,"output_tokens":5}}`))
		} else {
			if len(input.Messages) != 3 || len(input.Messages[2].Content) != 2 || input.Messages[2].Content[1]["tool_use_id"] != "b" {
				t.Error("tool results need grouping")
			}
			w.Write([]byte(`{"content":[{"type":"text","text":"done"}]}`))
		}
		round++
	}))
	defer server.Close()
	c := Config{BaseURL: server.URL + "/v1", Model: "demo", Format: "anthropic", Key: "demo"}
	history := []message{{Role: "system", Content: "system"}, {Role: "user", Content: "test"}}
	m, n, err := c.complete(t.Context(), history, false)
	if err != nil || len(m.Calls) != 2 || n != 15 {
		t.Fatal(m, n, err)
	}
	history = append(history, m, message{Role: "tool", ToolID: "a", Content: "ok"}, message{Role: "tool", ToolID: "b", Content: "ok"})
	m, _, err = c.complete(t.Context(), history, false)
	if err != nil || m.Content != "done" {
		t.Fatal(m, err)
	}
}
