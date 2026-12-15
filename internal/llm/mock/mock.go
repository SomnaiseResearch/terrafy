// Package mock is a scripted model provider for tests and offline demos.
package mock

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// Call is a scripted tool call.
type Call struct {
	Name  string         `json:"name" yaml:"name"`
	Input map[string]any `json:"input" yaml:"input"`
}

// Turn is one scripted assistant response.
type Turn struct {
	Thinking string `json:"thinking,omitempty" yaml:"thinking,omitempty"`
	Text     string `json:"text,omitempty" yaml:"text,omitempty"`
	Calls    []Call `json:"calls,omitempty" yaml:"calls,omitempty"`
}

// Provider replays turns in order. When the script runs out it answers with
// a short closing message.
type Provider struct {
	mu    sync.Mutex
	turns []Turn
	next  int
	// Delay slows down streaming to make demos readable.
	Delay time.Duration
	// Requests records every request for assertions in tests.
	Requests []*llm.Request
}

// New creates a provider from turns.
func New(turns ...Turn) *Provider { return &Provider{turns: turns} }

// FromFile loads a JSON script: an array of turns.
func FromFile(path string) (*Provider, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var turns []Turn
	if err := json.Unmarshal(data, &turns); err != nil {
		return nil, fmt.Errorf("parse mock script %s: %w", path, err)
	}
	return New(turns...), nil
}

// ID implements llm.Provider.
func (p *Provider) ID() string { return "mock" }

// Stream implements llm.Provider.
func (p *Provider) Stream(ctx context.Context, req *llm.Request, onEvent func(llm.Event)) (*llm.Response, error) {
	p.mu.Lock()
	p.Requests = append(p.Requests, req)
	var turn Turn
	if p.next < len(p.turns) {
		turn = p.turns[p.next]
		p.next++
	} else {
		turn = Turn{Text: "Done."}
	}
	n := len(p.Requests)
	p.mu.Unlock()

	resp := &llm.Response{Message: llm.Message{Role: llm.RoleAssistant}, Model: req.Model}
	if turn.Thinking != "" {
		if err := p.emit(ctx, turn.Thinking, func(s string) { onEvent(llm.Event{Kind: llm.EventThinkingDelta, Text: s}) }); err != nil {
			return nil, err
		}
		resp.Message.Parts = append(resp.Message.Parts, llm.Part{Kind: llm.PartThinking, Text: turn.Thinking, Origin: "mock"})
	}
	if turn.Text != "" {
		if err := p.emit(ctx, turn.Text, func(s string) { onEvent(llm.Event{Kind: llm.EventTextDelta, Text: s}) }); err != nil {
			return nil, err
		}
		resp.Message.Parts = append(resp.Message.Parts, llm.Part{Kind: llm.PartText, Text: turn.Text})
	}
	for i, c := range turn.Calls {
		id := fmt.Sprintf("call_%d_%d", n, i)
		input, _ := json.Marshal(c.Input)
		if c.Input == nil {
			input = []byte("{}")
		}
		onEvent(llm.Event{Kind: llm.EventToolCallStart, ToolCallID: id, ToolName: c.Name})
		onEvent(llm.Event{Kind: llm.EventToolCallDelta, ToolCallID: id, Text: string(input)})
		onEvent(llm.Event{Kind: llm.EventToolCallEnd, ToolCallID: id})
		resp.Message.Parts = append(resp.Message.Parts, llm.Part{Kind: llm.PartToolCall, ToolCallID: id, ToolName: c.Name, ToolInput: input})
	}
	resp.StopReason = llm.StopEndTurn
	if len(turn.Calls) > 0 {
		resp.StopReason = llm.StopToolUse
	}
	in := 0
	for _, m := range req.Messages {
		for _, part := range m.Parts {
			in += len(part.Text)/4 + len(part.ToolInput)/4
		}
	}
	resp.Usage = llm.Usage{InputTokens: in + 100, OutputTokens: len(turn.Text)/4 + 1}
	onEvent(llm.Event{Kind: llm.EventUsage, Usage: resp.Usage})
	return resp, nil
}

func (p *Provider) emit(ctx context.Context, text string, fn func(string)) error {
	if p.Delay == 0 {
		fn(text)
		return nil
	}
	for _, word := range strings.SplitAfter(text, " ") {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(p.Delay):
		}
		fn(word)
	}
	return nil
}
