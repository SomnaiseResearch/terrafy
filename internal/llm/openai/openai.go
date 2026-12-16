// Package openai adapts any server that speaks the OpenAI Chat Completions
// protocol (OpenAI, DeepSeek, OpenRouter, Gemini, Mistral, Groq, Ollama,
// LM Studio, vLLM and many more) to the provider-neutral llm interface.
package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"encoding/base64"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// Options configures the adapter.
type Options struct {
	ID      string
	BaseURL string
	APIKey  string
	Headers map[string]string
	// MaxTokensField is "max_tokens" (default) or "max_completion_tokens".
	MaxTokensField string
	// ReasoningEffort sends the reasoning_effort field.
	ReasoningEffort bool
	// ReplayReasoning sends reasoning_content back on assistant messages.
	ReplayReasoning bool
	HTTPClient      *http.Client
}

// Provider is an OpenAI-compatible client.
type Provider struct {
	o    Options
	http *http.Client
}

// New creates the adapter.
func New(o Options) *Provider {
	if o.MaxTokensField == "" {
		o.MaxTokensField = "max_tokens"
	}
	o.BaseURL = strings.TrimRight(o.BaseURL, "/")
	hc := o.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 0} // streams may run long; contexts bound them
	}
	return &Provider{o: o, http: hc}
}

// ID implements llm.Provider.
func (p *Provider) ID() string { return p.o.ID }

// wire types

type wireMessage struct {
	Role             string         `json:"role"`
	Content          any            `json:"content"`
	ReasoningContent *string        `json:"reasoning_content,omitempty"`
	ToolCalls        []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
}

type wireToolCall struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type wireTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type wireUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details,omitempty"`
	// DeepSeek reports cache hits separately.
	PromptCacheHitTokens int `json:"prompt_cache_hit_tokens,omitempty"`
}

type wireChunk struct {
	Choices []struct {
		Delta struct {
			Content          string         `json:"content"`
			ReasoningContent string         `json:"reasoning_content"`
			Reasoning        string         `json:"reasoning"`
			ToolCalls        []wireToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *wireUsage `json:"usage"`
	Model string     `json:"model"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// BuildBody converts a request to the JSON body. Exported for tests.
func (p *Provider) BuildBody(req *llm.Request) ([]byte, error) {
	body := map[string]any{
		"model":          req.Model,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
		"messages":       p.convertMessages(req),
	}
	if req.MaxTokens > 0 {
		body[p.o.MaxTokensField] = req.MaxTokens
	}
	if len(req.Tools) > 0 {
		tools := make([]wireTool, 0, len(req.Tools))
		for _, t := range req.Tools {
			var wt wireTool
			wt.Type = "function"
			wt.Function.Name = t.Name
			wt.Function.Description = t.Description
			wt.Function.Parameters = t.Schema
			tools = append(tools, wt)
		}
		body["tools"] = tools
	}
	if p.o.ReasoningEffort && req.Effort != "" {
		e := llm.ClampEffort(llm.LookupModel(p.o.ID, req.Model), req.Effort)
		if e == "" {
			e = req.Effort
			if e == "xhigh" || e == "max" {
				e = "high"
			}
		}
		body["reasoning_effort"] = e
	}
	return json.Marshal(body)
}

func (p *Provider) convertMessages(req *llm.Request) []wireMessage {
	var out []wireMessage
	var sys []string
	for _, b := range req.System {
		if strings.TrimSpace(b.Text) != "" {
			sys = append(sys, b.Text)
		}
	}
	if len(sys) > 0 {
		out = append(out, wireMessage{Role: "system", Content: strings.Join(sys, "\n\n")})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case llm.RoleAssistant:
			wm := wireMessage{Role: "assistant"}
			var text, reasoning strings.Builder
			for _, part := range m.Parts {
				switch part.Kind {
				case llm.PartText:
					text.WriteString(part.Text)
				case llm.PartThinking:
					if !part.Redacted && !strings.HasPrefix(part.Origin, "anthropic") {
						reasoning.WriteString(part.Text)
					}
				case llm.PartToolCall:
					var tc wireToolCall
					tc.ID = part.ToolCallID
					tc.Type = "function"
					tc.Function.Name = part.ToolName
					args := string(part.ToolInput)
					if args == "" {
						args = "{}"
					}
					tc.Function.Arguments = args
					wm.ToolCalls = append(wm.ToolCalls, tc)
				}
			}
			if text.Len() > 0 {
				wm.Content = text.String()
			}
			if p.o.ReplayReasoning {
				// Some servers (DeepSeek in thinking mode) reject assistant
				// turns without the field, so send it even when empty.
				r := reasoning.String()
				wm.ReasoningContent = &r
			}
			if wm.Content == nil && len(wm.ToolCalls) == 0 {
				continue
			}
			out = append(out, wm)
		default:
			// Tool results become role "tool" messages; text and images stay
			// with the user.
			var text strings.Builder
			var images []map[string]any
			for _, part := range m.Parts {
				switch part.Kind {
				case llm.PartToolResult:
					content := part.Text
					if part.IsError {
						content = "ERROR: " + content
					}
					out = append(out, wireMessage{Role: "tool", ToolCallID: part.ToolCallID, Content: content})
				case llm.PartText:
					if text.Len() > 0 {
						text.WriteString("\n\n")
					}
					text.WriteString(part.Text)
				case llm.PartImage:
					if len(part.Data) > 0 {
						images = append(images, map[string]any{"type": "image_url", "image_url": map[string]any{
							"url": "data:" + part.MediaType + ";base64," + base64.StdEncoding.EncodeToString(part.Data)}})
					}
				}
			}
			switch {
			case len(images) > 0:
				// Only a message with images uses the array form; plain
				// text stays a string for servers that know no other.
				content := []map[string]any{{"type": "text", "text": text.String()}}
				out = append(out, wireMessage{Role: "user", Content: append(content, images...)})
			case text.Len() > 0:
				out = append(out, wireMessage{Role: "user", Content: text.String()})
			}
		}
	}
	return out
}

// Stream implements llm.Provider.
func (p *Provider) Stream(ctx context.Context, req *llm.Request, onEvent func(llm.Event)) (*llm.Response, error) {
	body, err := p.BuildBody(req)
	if err != nil {
		return nil, err
	}
	const maxAttempts = 4
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		resp, emitted, err := p.streamOnce(ctx, req.Model, body, onEvent)
		if err == nil {
			textToolCalls(resp, req)
			return resp, nil
		}
		lastErr = err
		var apiErr *llm.APIError
		isAPI := errors.As(err, &apiErr)
		// A connection that drops mid-answer is repeated from the start;
		// the consumer discards what streamed (Restart).
		restart := isAPI && emitted && apiErr.Restartable
		retry := isAPI && (apiErr.Retryable || restart)
		if (emitted && !restart) || !retry || ctx.Err() != nil || attempt == maxAttempts {
			break
		}
		wait := time.Duration(attempt*attempt) * time.Second
		if apiErr != nil && apiErr.Status == 429 {
			wait *= 2
		}
		onEvent(llm.Event{Kind: llm.EventRetry, Attempt: attempt, Wait: wait.String(), Restart: restart})
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil, lastErr
}

type toolAcc struct {
	id, name string
	args     strings.Builder
	started  bool
}

// streamIdle is how long a stream may stay silent (not even a keep-alive
// line) before it counts as stalled and the request is sent again.
var streamIdle = 10 * time.Minute

// errStalled ends a request whose stream stopped sending.
var errStalled = errors.New("the stream sent nothing for too long")

// idleReader cancels its request when no bytes arrive for a while.
type idleReader struct {
	r     io.Reader
	timer *time.Timer
	idle  time.Duration
}

func (i *idleReader) Read(b []byte) (int, error) {
	n, err := i.r.Read(b)
	if n > 0 {
		i.timer.Reset(i.idle)
	}
	return n, err
}

func (p *Provider) streamOnce(ctx context.Context, model string, body []byte, onEvent func(llm.Event)) (*llm.Response, bool, error) {
	parent := ctx
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.o.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if p.o.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.o.APIKey)
	}
	for k, v := range p.o.Headers {
		httpReq.Header.Set(k, v)
	}
	res, err := p.http.Do(httpReq)
	if err != nil {
		return nil, false, &llm.APIError{Provider: p.o.ID, Message: err.Error(), Retryable: ctx.Err() == nil}
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		return nil, false, &llm.APIError{
			Provider:  p.o.ID,
			Status:    res.StatusCode,
			Message:   errorMessage(data),
			Retryable: res.StatusCode == 429 || res.StatusCode >= 500,
		}
	}

	var (
		text, reasoning strings.Builder
		tools           = map[int]*toolAcc{}
		finish          string
		usage           llm.Usage
		respModel       = model
		emitted         bool
		done            bool
	)
	// A server that stops sending without closing the connection would
	// hang the run forever (the HTTP client has no timeout: streams run
	// long).
	watchdog := time.AfterFunc(streamIdle, func() { cancel(errStalled) })
	defer watchdog.Stop()
	sc := bufio.NewScanner(&idleReader{r: res.Body, timer: watchdog, idle: streamIdle})
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			done = true
			break
		}
		var chunk wireChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil {
			return nil, emitted, &llm.APIError{Provider: p.o.ID, Message: chunk.Error.Message, Retryable: !emitted}
		}
		if chunk.Model != "" {
			respModel = chunk.Model
		}
		if chunk.Usage != nil {
			usage = convertUsage(chunk.Usage)
			onEvent(llm.Event{Kind: llm.EventUsage, Usage: usage})
		}
		for _, ch := range chunk.Choices {
			d := ch.Delta
			if d.Content != "" {
				emitted = true
				text.WriteString(d.Content)
				onEvent(llm.Event{Kind: llm.EventTextDelta, Text: d.Content})
			}
			if r := d.ReasoningContent + d.Reasoning; r != "" {
				emitted = true
				reasoning.WriteString(r)
				onEvent(llm.Event{Kind: llm.EventThinkingDelta, Text: r})
			}
			for i, tc := range d.ToolCalls {
				idx := i
				if tc.Index != nil {
					idx = *tc.Index
				}
				acc := tools[idx]
				if acc == nil {
					acc = &toolAcc{}
					tools[idx] = acc
				}
				if tc.ID != "" {
					acc.id = tc.ID
				}
				if tc.Function.Name != "" {
					acc.name += tc.Function.Name
				}
				if !acc.started && acc.name != "" {
					acc.started = true
					emitted = true
					if acc.id == "" {
						acc.id = fmt.Sprintf("call_%d", idx)
					}
					onEvent(llm.Event{Kind: llm.EventToolCallStart, ToolCallID: acc.id, ToolName: acc.name})
				}
				if tc.Function.Arguments != "" {
					acc.args.WriteString(tc.Function.Arguments)
					onEvent(llm.Event{Kind: llm.EventToolCallDelta, ToolCallID: acc.id, Text: tc.Function.Arguments})
				}
			}
			if ch.FinishReason != "" {
				finish = ch.FinishReason
			}
		}
	}
	if err := sc.Err(); err != nil {
		if context.Cause(ctx) == errStalled {
			return nil, emitted, &llm.APIError{Provider: p.o.ID, Message: fmt.Sprintf("stream: no data for %s", streamIdle), Retryable: !emitted, Restartable: true}
		}
		return nil, emitted, &llm.APIError{Provider: p.o.ID, Message: "stream: " + err.Error(), Retryable: !emitted, Restartable: parent.Err() == nil}
	}
	if !done && finish == "" && parent.Err() == nil {
		// The connection closed cleanly in the middle of the answer: the
		// tool calls or the text may be cut off.
		return nil, emitted, &llm.APIError{Provider: p.o.ID, Message: "stream: the connection closed before the response was complete", Retryable: !emitted, Restartable: true}
	}

	resp := &llm.Response{Message: llm.Message{Role: llm.RoleAssistant}, Usage: usage, Model: respModel}
	if reasoning.Len() > 0 {
		resp.Message.Parts = append(resp.Message.Parts, llm.Part{Kind: llm.PartThinking, Text: reasoning.String(), Origin: p.o.ID + "/" + respModel})
	}
	if text.Len() > 0 {
		resp.Message.Parts = append(resp.Message.Parts, llm.Part{Kind: llm.PartText, Text: text.String()})
	}
	idxs := make([]int, 0, len(tools))
	for i := range tools {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	for _, i := range idxs {
		acc := tools[i]
		if acc.name == "" {
			continue
		}
		onEvent(llm.Event{Kind: llm.EventToolCallEnd, ToolCallID: acc.id})
		args := strings.TrimSpace(acc.args.String())
		if args == "" {
			args = "{}"
		}
		// Weaker and local models break the JSON in known ways (raw
		// newlines in strings, trailing commas, Python literals, a second
		// encoding); repaired here, the call runs instead of costing a
		// round with an error.
		if fixed, ok := llm.RepairJSON(args); ok {
			args = fixed
		}
		resp.Message.Parts = append(resp.Message.Parts, llm.Part{
			Kind:       llm.PartToolCall,
			ToolCallID: acc.id,
			ToolName:   acc.name,
			ToolInput:  json.RawMessage(args),
		})
	}
	switch finish {
	case "tool_calls", "function_call":
		resp.StopReason = llm.StopToolUse
	case "length":
		resp.StopReason = llm.StopMaxTokens
	case "content_filter":
		resp.StopReason = llm.StopRefusal
		resp.StopDetail = "content_filter"
	default:
		resp.StopReason = llm.StopEndTurn
		if len(resp.Message.ToolCalls()) > 0 {
			// Some servers report "stop" even when they emitted tool calls.
			resp.StopReason = llm.StopToolUse
		}
	}
	return resp, emitted, nil
}

// textToolCalls turns tool calls that a model wrote as text, in the
// <tool_call> format of open models, into calls: servers without a tool
// call parser for the model pass them through as text. Only calls of
// offered tools count.
func textToolCalls(resp *llm.Response, req *llm.Request) {
	if resp == nil || len(req.Tools) == 0 || len(resp.Message.ToolCalls()) > 0 {
		return
	}
	known := map[string]bool{}
	for _, t := range req.Tools {
		known[t.Name] = true
	}
	var parts []llm.Part
	var calls []llm.Part
	for _, part := range resp.Message.Parts {
		if part.Kind == llm.PartText && strings.Contains(part.Text, "<tool_call>") {
			found, rest := llm.TextToolCalls(part.Text, func(n string) bool { return known[n] })
			for _, c := range found {
				calls = append(calls, llm.Part{Kind: llm.PartToolCall, ToolCallID: fmt.Sprintf("call_text_%d_%d", time.Now().UnixNano(), len(calls)),
					ToolName: c.Name, ToolInput: c.Input})
			}
			if len(found) > 0 {
				part.Text = rest
			}
			if part.Text == "" {
				continue
			}
		}
		parts = append(parts, part)
	}
	if len(calls) == 0 {
		return
	}
	resp.Message.Parts = append(parts, calls...)
	resp.StopReason = llm.StopToolUse
}

func convertUsage(u *wireUsage) llm.Usage {
	out := llm.Usage{InputTokens: u.PromptTokens, OutputTokens: u.CompletionTokens}
	cached := u.PromptCacheHitTokens
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > cached {
		cached = u.PromptTokensDetails.CachedTokens
	}
	if cached > 0 && cached <= out.InputTokens {
		out.InputTokens -= cached
		out.CacheReadTokens = cached
	}
	if u.CompletionTokensDetails != nil {
		out.ReasoningTokens = u.CompletionTokensDetails.ReasoningTokens
	}
	return out
}

func errorMessage(data []byte) string {
	var e struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error != nil {
		switch v := e.Error.(type) {
		case string:
			return v
		case map[string]any:
			if m, ok := v["message"].(string); ok {
				return m
			}
		}
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 500 {
		s = s[:500] + "..."
	}
	if s == "" {
		s = "empty error response"
	}
	return s
}

// ListModels returns the ids of the chat models the server lists.
func (p *Provider) ListModels(ctx context.Context) ([]string, error) {
	models, err := p.Models(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(models))
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

// nonChatRE matches model ids that cannot hold a conversation with tools:
// embeddings, speech, images, moderation, rerankers.
var nonChatRE = regexp.MustCompile(`(?i)(embed|tts|whisper|transcri|dall-e|moderation|image|imagen|veo|audio|realtime|speech|rerank|guard|aqa|-ocr|lyria|sora)`)

// Models lists the server's chat models with what it says about them:
// OpenRouter, SambaNova, Together, Fireworks and gateways give context
// windows, output limits and prices. Models the server marks as unable to
// call tools, and embedding, speech and image models, are left out:
// Terrafy works through tools.
func (p *Provider) Models(ctx context.Context) ([]llm.ModelInfo, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, p.o.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	if p.o.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.o.APIKey)
	}
	for k, v := range p.o.Headers {
		httpReq.Header.Set(k, v)
	}
	res, err := p.http.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<10))
		return nil, fmt.Errorf("HTTP %s: %s", strconv.Itoa(res.StatusCode), errorMessage(data))
	}
	var out struct {
		Data []listedModel `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&out); err != nil {
		return nil, err
	}
	var models []llm.ModelInfo
	for _, d := range out.Data {
		if m, ok := d.info(p.ID()); ok {
			models = append(models, m)
		}
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return models, nil
}

// listedModel is one entry of a /models answer; servers fill different
// fields.
type listedModel struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Type                string   `json:"type"`           // gateways: language, embedding, image
	ContextLength       int      `json:"context_length"` // OpenRouter, SambaNova, Together, Fireworks
	ContextWindow       int      `json:"context_window"` // Groq, gateways
	MaxCompletionTokens int      `json:"max_completion_tokens"`
	MaxTokens           int      `json:"max_tokens"`
	SupportedParameters []string `json:"supported_parameters"` // OpenRouter
	TopProvider         struct {
		MaxCompletionTokens int `json:"max_completion_tokens"`
	} `json:"top_provider"`
	Pricing struct {
		Prompt     json.RawMessage `json:"prompt"`     // OpenRouter: USD per token
		Completion json.RawMessage `json:"completion"` // OpenRouter
		Input      json.RawMessage `json:"input"`      // gateways: USD per token
		Output     json.RawMessage `json:"output"`
	} `json:"pricing"`
}

func (d listedModel) info(provider string) (llm.ModelInfo, bool) {
	id := strings.TrimPrefix(d.ID, "models/") // Gemini lists models/<id>
	if id == "" || nonChatRE.MatchString(id) || (d.Type != "" && d.Type != "language" && d.Type != "chat" && d.Type != "model") {
		return llm.ModelInfo{}, false
	}
	if len(d.SupportedParameters) > 0 && !slices.Contains(d.SupportedParameters, "tools") {
		return llm.ModelInfo{}, false
	}
	m := llm.ModelInfo{Provider: provider, ID: id, Name: d.Name}
	m.ContextWindow = max(d.ContextLength, d.ContextWindow)
	m.MaxOutput = max(d.MaxCompletionTokens, d.TopProvider.MaxCompletionTokens, d.MaxTokens)
	if m.MaxOutput >= m.ContextWindow && m.ContextWindow > 0 {
		m.MaxOutput = 0 // a limit as large as the window says nothing
	}
	in, iok := perMillion(d.Pricing.Prompt, d.Pricing.Input)
	outp, ook := perMillion(d.Pricing.Completion, d.Pricing.Output)
	if iok && ook {
		m.InputPrice, m.OutputPrice, m.PriceKnown = in, outp, true
	}
	return m, true
}

// perMillion reads a price per token (a number or a decimal string) as
// USD per million tokens.
func perMillion(values ...json.RawMessage) (float64, bool) {
	for _, raw := range values {
		if len(raw) == 0 {
			continue
		}
		var f float64
		if json.Unmarshal(raw, &f) == nil {
			return f * 1e6, true
		}
		var str string
		if json.Unmarshal(raw, &str) == nil {
			if v, err := strconv.ParseFloat(str, 64); err == nil && v >= 0 {
				return v * 1e6, true
			}
		}
	}
	return 0, false
}
