// Package agent orchestrates model turns without giving the model a save tool.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terra/internal/tools"
)

type Config struct{ BaseURL, Model, Key string }

func FromEnv() Config {
	override := os.Getenv("TERRA_MODEL")
	var c Config
	switch {
	case os.Getenv("TERRA_BASE_URL") != "":
		c = Config{os.Getenv("TERRA_BASE_URL"), override, os.Getenv("TERRA_API_KEY")}
	case os.Getenv("OPENAI_API_KEY") != "":
		c = Config{"https://api.openai.com/v1", "gpt-5.4-mini", os.Getenv("OPENAI_API_KEY")}
	case os.Getenv("DEEPSEEK_API_KEY") != "":
		c = Config{"https://api.deepseek.com", "deepseek-v4-pro", os.Getenv("DEEPSEEK_API_KEY")}
	}
	if override != "" {
		c.Model = override
	}
	return c
}

func (c Config) Ready() error {
	if c.Model == "" || c.BaseURL == "" {
		return errors.New("set OPENAI_API_KEY or DEEPSEEK_API_KEY, or configure TERRA_BASE_URL and TERRA_MODEL for a compatible endpoint")
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("invalid model API base URL")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())) {
		return errors.New("use HTTPS for remote model endpoints")
	}
	return nil
}

type call struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}
type message struct {
	Role      string  `json:"role"`
	Content   string  `json:"content"`
	ToolID    string  `json:"tool_call_id,omitempty"`
	Calls     []call  `json:"tool_calls,omitempty"`
	Reasoning *string `json:"reasoning_content,omitempty"`
}

func (c Config) complete(ctx context.Context, messages []message, requireTool bool) (message, int, error) {
	var zero message
	specs := make([]any, 0, len(tools.Definitions))
	for _, d := range tools.Definitions {
		specs = append(specs, d.Schema())
	}
	body := map[string]any{"model": c.Model, "messages": messages, "tools": specs}
	if requireTool {
		body["tool_choice"] = "required"
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return zero, 0, err
	}
	if len(payload) > 650000 {
		return zero, 0, errors.New("turn context limit reached. Split the task and continue from the staged diff")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(c.BaseURL, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return zero, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	cl := &http.Client{Timeout: 180 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := cl.Do(req)
	if err != nil {
		return zero, 0, fmt.Errorf("model connection: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return zero, 0, fmt.Errorf("model API HTTP %d (%s). Check credentials, endpoint, model, quota and tool support", res.StatusCode, http.StatusText(res.StatusCode))
	}
	var reply struct {
		Choices []struct {
			Message message
			Finish  string `json:"finish_reason"`
		}
		Usage struct {
			Total int `json:"total_tokens"`
		}
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&reply); err != nil {
		return zero, 0, fmt.Errorf("expected Chat Completions JSON: %w", err)
	}
	if len(reply.Choices) == 0 {
		return zero, 0, errors.New("model produced no choices")
	}
	choice := reply.Choices[0]
	if choice.Finish == "length" || choice.Finish == "content_filter" {
		return zero, reply.Usage.Total, fmt.Errorf("incomplete model response: %s", choice.Finish)
	}
	m := choice.Message
	m.Role = "assistant"
	m.ToolID = ""
	if len(m.Calls) == 0 && strings.TrimSpace(m.Content) == "" {
		return zero, 0, errors.New("empty model reply, check tool-calling support")
	}
	return m, reply.Usage.Total, nil
}
