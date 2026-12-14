package agent

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/tools"
)

// messagesProtocol implements Anthropic Messages. Parallel tool results must
// immediately follow their assistant message in one user content array.
type messagesProtocol struct{}

func (messagesProtocol) authorize(req *http.Request, key string) {
	if key != "" {
		req.Header.Set("x-api-key", key)
	}
	req.Header.Set("anthropic-version", "2023-06-01")
}
func (messagesProtocol) request(c Config, messages []message, force bool) (string, map[string]any) {
	type turn struct {
		Role    string `json:"role"`
		Content []any  `json:"content"`
	}
	var turns []turn
	var instructions string
	for _, m := range messages {
		if m.Role == "system" {
			instructions = m.Content
			continue
		}
		role := m.Role
		if role == "tool" {
			role = "user"
		}
		if len(turns) == 0 || turns[len(turns)-1].Role != role {
			turns = append(turns, turn{Role: role})
		}
		dst := &turns[len(turns)-1]
		if m.Role == "tool" {
			dst.Content = append(dst.Content, map[string]any{"type": "tool_result", "tool_use_id": m.ToolID, "content": m.Content, "is_error": strings.HasPrefix(m.Content, "Error:")})
			continue
		}
		if m.Content != "" {
			dst.Content = append(dst.Content, map[string]string{"type": "text", "text": m.Content})
		}
		for _, use := range m.Calls {
			dst.Content = append(dst.Content, map[string]any{"type": "tool_use", "id": use.ID, "name": use.Function.Name, "input": json.RawMessage(use.Function.Arguments)})
		}
	}
	var specs []any
	for _, d := range tools.Definitions {
		specs = append(specs, map[string]any{"name": d.Name, "description": d.Description, "input_schema": d.Parameters()})
	}
	body := map[string]any{"model": c.Model, "max_tokens": 8192, "system": instructions, "messages": turns, "tools": specs}
	if force {
		body["tool_choice"] = map[string]string{"type": "any"}
	}
	return "/messages", body
}

func (messagesProtocol) decode(r io.Reader) (message, int, error) {
	var reply struct {
		Content []struct {
			Type, Text, ID, Name string
			Input                json.RawMessage
		}
		Stop  string `json:"stop_reason"`
		Usage struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
		}
	}
	var m message
	if err := json.NewDecoder(r).Decode(&reply); err != nil {
		return m, 0, errors.New("expected Anthropic Messages JSON")
	}
	n := reply.Usage.Input + reply.Usage.Output
	if reply.Stop == "max_tokens" {
		return m, n, errors.New("incomplete model response, output limit reached")
	}
	m.Role = "assistant"
	for _, block := range reply.Content {
		switch block.Type {
		case "text":
			m.Content += block.Text
		case "tool_use":
			item := call{ID: block.ID, Type: "function"}
			item.Function.Name = block.Name
			item.Function.Arguments = string(block.Input)
			m.Calls = append(m.Calls, item)
		}
	}
	if len(m.Calls) == 0 && m.Content == "" {
		return m, n, errors.New("empty Messages response")
	}
	return m, n, nil
}
