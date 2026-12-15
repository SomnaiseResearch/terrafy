// Package llm defines a provider-neutral model interface: messages, tool
// specifications, streaming events and usage accounting. Provider adapters
// live in sub-packages and translate to and from their wire formats.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// Role is the author of a message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// PartKind tells which fields of a Part are set.
type PartKind string

const (
	PartText       PartKind = "text"
	PartThinking   PartKind = "thinking"
	PartToolCall   PartKind = "tool_call"
	PartToolResult PartKind = "tool_result"
	PartImage      PartKind = "image"
)

// Part is one content block of a message.
type Part struct {
	Kind PartKind `json:"kind"`

	// Text holds text, thinking text, or the content of a tool result.
	Text string `json:"text,omitempty"`

	// Thinking metadata. Signature and Redacted data must be replayed
	// unchanged to the provider that produced them.
	Signature string `json:"signature,omitempty"`
	Redacted  bool   `json:"redacted,omitempty"`
	// Origin names the provider and model that produced a thinking part, so
	// adapters can drop reasoning that another model cannot read.
	Origin string `json:"origin,omitempty"`

	// Tool call and tool result fields.
	ToolCallID string          `json:"tool_call_id,omitempty"`
	ToolName   string          `json:"tool_name,omitempty"`
	ToolInput  json.RawMessage `json:"tool_input,omitempty"`
	IsError    bool            `json:"is_error,omitempty"`

	// Image fields.
	MediaType string `json:"media_type,omitempty"`
	Data      []byte `json:"data,omitempty"`
}

// Message is one turn of a conversation.
type Message struct {
	Role  Role   `json:"role"`
	Parts []Part `json:"parts"`
}

// Text returns the concatenated text parts of the message.
func (m Message) Text() string {
	var s string
	for _, p := range m.Parts {
		if p.Kind == PartText {
			s += p.Text
		}
	}
	return s
}

// ToolCalls returns the tool call parts of the message.
func (m Message) ToolCalls() []Part {
	var calls []Part
	for _, p := range m.Parts {
		if p.Kind == PartToolCall {
			calls = append(calls, p)
		}
	}
	return calls
}

// UserText builds a user message with one text part.
func UserText(text string) Message {
	return Message{Role: RoleUser, Parts: []Part{{Kind: PartText, Text: text}}}
}

// ToolSpec describes a tool the model may call.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"input_schema"`
}

// SystemBlock is one section of the system prompt. Cache marks the end of a
// stable prefix that providers with prompt caching may cache.
type SystemBlock struct {
	Text  string
	Cache bool
}

// Request is a provider-neutral model request.
type Request struct {
	Model     string
	System    []SystemBlock
	Messages  []Message
	Tools     []ToolSpec
	MaxTokens int
	// Effort is low, medium, high, xhigh or max. Empty uses the provider default.
	Effort string
	// ShowThinking asks providers to return readable reasoning summaries.
	ShowThinking bool
	// SessionID lets providers group requests (used for caching hints).
	SessionID string
}

// StopReason explains why a response ended.
type StopReason string

const (
	StopEndTurn   StopReason = "end_turn"
	StopToolUse   StopReason = "tool_use"
	StopMaxTokens StopReason = "max_tokens"
	StopRefusal   StopReason = "refusal"
	StopPause     StopReason = "pause"
	StopOther     StopReason = "other"
)

// Usage counts tokens of one response.
type Usage struct {
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	CacheReadTokens  int `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
	ReasoningTokens  int `json:"reasoning_tokens,omitempty"`
}

// Add accumulates other into u.
func (u *Usage) Add(o Usage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheReadTokens += o.CacheReadTokens
	u.CacheWriteTokens += o.CacheWriteTokens
	u.ReasoningTokens += o.ReasoningTokens
}

// ContextTokens is the size of the prompt the model saw.
func (u Usage) ContextTokens() int {
	return u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
}

// Response is a completed model response.
type Response struct {
	Message    Message
	StopReason StopReason
	// StopDetail carries provider detail, e.g. a refusal category.
	StopDetail string
	Usage      Usage
	Model      string
}

// EventKind identifies a streaming event.
type EventKind int

const (
	EventTextDelta EventKind = iota
	EventThinkingDelta
	EventToolCallStart
	EventToolCallDelta
	EventToolCallEnd
	EventUsage
	EventRetry
)

// Event is one streaming update.
type Event struct {
	Kind       EventKind
	Text       string
	ToolCallID string
	ToolName   string
	Usage      Usage
	// Attempt and Wait describe a retry after a transient error.
	Attempt int
	Wait    string
	// Restart says that the text streamed so far is discarded and the
	// response starts over.
	Restart bool
}

// Provider streams model responses.
type Provider interface {
	// ID is the provider key, e.g. "anthropic".
	ID() string
	// Stream sends the request, reports deltas to onEvent and returns the
	// complete response.
	Stream(ctx context.Context, req *Request, onEvent func(Event)) (*Response, error)
}

// APIError is a provider error with an HTTP status.
type APIError struct {
	Provider  string
	Status    int
	Message   string
	Retryable bool
	// Restartable marks a connection that broke during the response: the
	// request can be sent again even after part of the answer streamed,
	// if the consumer discards that part (Event.Restart).
	Restartable bool
}

func (e *APIError) Error() string {
	if e.Status > 0 {
		return fmt.Sprintf("%s: HTTP %d: %s", e.Provider, e.Status, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Provider, e.Message)
}

// ErrNoCredentials is returned when a provider has no API key.
var ErrNoCredentials = errors.New("no credentials configured")

// MaxImage is the largest image Terrafy sends; providers refuse bigger ones
// (Anthropic at 5 MB).
const MaxImage = 5 << 20

// ImagePart returns data as an image part when it is a PNG, JPEG, GIF or
// WebP image, the formats every provider with image input reads. The size
// is the caller's to check against MaxImage.
func ImagePart(data []byte) (Part, bool) {
	switch mt := http.DetectContentType(data); mt {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return Part{Kind: PartImage, MediaType: mt, Data: data}, true
	}
	return Part{}, false
}
