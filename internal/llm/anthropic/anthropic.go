// Package anthropic adapts the Claude Messages API (through the official Go
// SDK) to the provider-neutral llm interface.
package anthropic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// Options configures the adapter.
type Options struct {
	ID      string
	APIKey  string
	BaseURL string
	Headers map[string]string
	// Fallbacks enables server-side refusal fallbacks on models that support them.
	Fallbacks bool
}

// Provider talks to the Claude API.
type Provider struct {
	id        string
	client    sdk.Client
	fallbacks bool
}

// New creates the adapter. Without an explicit key the SDK resolves
// credentials itself (ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN or a profile
// created with `ant auth login`).
func New(o Options) *Provider {
	opts := []option.RequestOption{option.WithMaxRetries(3)}
	if o.APIKey != "" {
		opts = append(opts, option.WithAPIKey(o.APIKey))
	}
	if o.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(o.BaseURL))
	}
	for k, v := range o.Headers {
		opts = append(opts, option.WithHeader(k, v))
	}
	id := o.ID
	if id == "" {
		id = "anthropic"
	}
	return &Provider{id: id, client: sdk.NewClient(opts...), fallbacks: o.Fallbacks}
}

// ID implements llm.Provider.
func (p *Provider) ID() string { return p.id }

// Stream implements llm.Provider.
func (p *Provider) Stream(ctx context.Context, req *llm.Request, onEvent func(llm.Event)) (*llm.Response, error) {
	info := llm.LookupModel("anthropic", req.Model)
	params := p.buildParams(req, info)

	const maxAttempts = 4
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		resp, emitted, err := p.streamOnce(ctx, params, onEvent)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		// A stream that already produced output is asked again only when
		// the connection itself broke; the consumer discards what streamed.
		restart := emitted && connectionDropped(err)
		if (emitted && !restart) || !retryable(err) || ctx.Err() != nil || attempt == maxAttempts {
			break
		}
		wait := time.Duration(attempt*attempt) * time.Second
		onEvent(llm.Event{Kind: llm.EventRetry, Attempt: attempt, Wait: wait.String(), Restart: restart})
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil, p.wrapError(lastErr)
}

func (p *Provider) streamOnce(ctx context.Context, params sdk.BetaMessageNewParams, onEvent func(llm.Event)) (*llm.Response, bool, error) {
	stream := p.client.Beta.Messages.NewStreaming(ctx, params)
	defer stream.Close()

	var msg sdk.BetaMessage
	toolIDs := map[int64]string{}
	emitted := false
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return nil, emitted, err
		}
		switch ev.Type {
		case "content_block_start":
			if ev.ContentBlock.Type == "tool_use" {
				toolIDs[ev.Index] = ev.ContentBlock.ID
				emitted = true
				onEvent(llm.Event{Kind: llm.EventToolCallStart, ToolCallID: ev.ContentBlock.ID, ToolName: ev.ContentBlock.Name})
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "text_delta":
				emitted = true
				onEvent(llm.Event{Kind: llm.EventTextDelta, Text: ev.Delta.Text})
			case "thinking_delta":
				emitted = true
				onEvent(llm.Event{Kind: llm.EventThinkingDelta, Text: ev.Delta.Thinking})
			case "input_json_delta":
				onEvent(llm.Event{Kind: llm.EventToolCallDelta, ToolCallID: toolIDs[ev.Index], Text: ev.Delta.PartialJSON})
			}
		case "content_block_stop":
			if id, ok := toolIDs[ev.Index]; ok {
				onEvent(llm.Event{Kind: llm.EventToolCallEnd, ToolCallID: id})
			}
		case "message_delta":
			onEvent(llm.Event{Kind: llm.EventUsage, Usage: convertUsage(msg.Usage)})
		}
	}
	if err := stream.Err(); err != nil {
		return nil, emitted, err
	}
	return p.convertResponse(&msg), emitted, nil
}

func (p *Provider) buildParams(req *llm.Request, info llm.ModelInfo) sdk.BetaMessageNewParams {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 || (info.MaxOutput > 0 && maxTokens > info.MaxOutput) {
		maxTokens = info.MaxOutput
	}
	params := sdk.BetaMessageNewParams{
		Model:     sdk.Model(req.Model),
		MaxTokens: int64(maxTokens),
		Messages:  convertMessages(req.Messages),
		// Automatic caching places a breakpoint on the conversation tail.
		CacheControl: sdk.NewBetaCacheControlEphemeralParam(),
	}
	for _, b := range req.System {
		if strings.TrimSpace(b.Text) == "" {
			continue
		}
		block := sdk.BetaTextBlockParam{Text: b.Text}
		if b.Cache {
			block.CacheControl = sdk.NewBetaCacheControlEphemeralParam()
		}
		params.System = append(params.System, block)
	}
	for _, t := range req.Tools {
		params.Tools = append(params.Tools, convertTool(t))
	}
	if info.Reasoning {
		display := sdk.BetaThinkingConfigAdaptiveDisplayOmitted
		if req.ShowThinking {
			display = sdk.BetaThinkingConfigAdaptiveDisplaySummarized
		}
		// Thinking blocks are bound to the conversation prefix. The agent's
		// context self-management and compaction edit history, so failing
		// blocks are dropped instead of failing the request.
		params.Thinking = sdk.BetaThinkingConfigParamUnion{
			OfAdaptive: &sdk.BetaThinkingConfigAdaptiveParam{
				Display:      display,
				BlockBinding: sdk.BetaThinkingBlockBindingParam{PrefixMismatchBehavior: sdk.BetaThinkingPrefixMismatchBehaviorDropBlock},
			},
		}
		params.Betas = append(params.Betas, sdk.AnthropicBetaThinkingBindingControls2026_08_01)
		if e := llm.ClampEffort(info, req.Effort); e != "" {
			params.OutputConfig = sdk.BetaOutputConfigParam{Effort: sdk.BetaOutputConfigEffort(e)}
		}
	}
	if p.fallbacks && info.Fallbacks {
		params.Fallbacks = sdk.BetaFallbacksParamOfDefault()
		params.Betas = append(params.Betas, sdk.AnthropicBetaServerSideFallback2026_07_01)
	}
	return params
}

func convertTool(t llm.ToolSpec) sdk.BetaToolUnionParam {
	var schema struct {
		Properties any            `json:"properties"`
		Required   []string       `json:"required"`
		Extra      map[string]any `json:"-"`
	}
	_ = json.Unmarshal(t.Schema, &schema)
	var raw map[string]any
	_ = json.Unmarshal(t.Schema, &raw)
	extra := map[string]any{}
	for k, v := range raw {
		switch k {
		case "type", "properties", "required":
		default:
			extra[k] = v
		}
	}
	tool := sdk.BetaToolParam{
		Name:        t.Name,
		Description: sdk.String(t.Description),
		InputSchema: sdk.BetaToolInputSchemaParam{
			Properties:  schema.Properties,
			Required:    schema.Required,
			ExtraFields: extra,
		},
		// Large tool inputs (file bodies) stream as they are generated; the
		// agent validates every input before running the tool.
		EagerInputStreaming: sdk.Bool(true),
	}
	return sdk.BetaToolUnionParam{OfTool: &tool}
}

func convertMessages(msgs []llm.Message) []sdk.BetaMessageParam {
	out := make([]sdk.BetaMessageParam, 0, len(msgs))
	for _, m := range msgs {
		var blocks []sdk.BetaContentBlockParamUnion
		for _, part := range m.Parts {
			switch part.Kind {
			case llm.PartText:
				if strings.TrimSpace(part.Text) != "" {
					blocks = append(blocks, sdk.NewBetaTextBlock(part.Text))
				}
			case llm.PartThinking:
				// Only Claude can read Claude's thinking; other reasoning is dropped.
				if !strings.HasPrefix(part.Origin, "anthropic") {
					continue
				}
				if part.Redacted {
					blocks = append(blocks, sdk.NewBetaRedactedThinkingBlock(part.Text))
				} else if part.Signature != "" {
					blocks = append(blocks, sdk.NewBetaThinkingBlock(part.Signature, part.Text))
				}
			case llm.PartToolCall:
				var input any = map[string]any{}
				if len(part.ToolInput) > 0 && json.Valid(part.ToolInput) {
					input = json.RawMessage(part.ToolInput)
				}
				blocks = append(blocks, sdk.NewBetaToolUseBlock(part.ToolCallID, input, part.ToolName))
			case llm.PartToolResult:
				text := part.Text
				if text == "" {
					text = "(no output)"
				}
				blocks = append(blocks, sdk.NewBetaToolResultBlock(part.ToolCallID, text, part.IsError))
			case llm.PartImage:
				if len(part.Data) > 0 {
					blocks = append(blocks, sdk.NewBetaImageBlock(sdk.BetaBase64ImageSourceParam{
						Data:      base64.StdEncoding.EncodeToString(part.Data),
						MediaType: sdk.BetaBase64ImageSourceMediaType(part.MediaType),
					}))
				}
			}
		}
		if len(blocks) == 0 {
			continue
		}
		if m.Role == llm.RoleAssistant {
			out = append(out, sdk.BetaMessageParam{OfAssistant: &sdk.BetaAssistantMessageParam{Content: blocks}})
		} else {
			out = append(out, sdk.NewBetaUserMessage(blocks...))
		}
	}
	return out
}

func (p *Provider) convertResponse(msg *sdk.BetaMessage) *llm.Response {
	resp := &llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant},
		Usage:   convertUsage(msg.Usage),
		Model:   string(msg.Model),
	}
	origin := "anthropic/" + string(msg.Model)
	for _, block := range msg.Content {
		switch b := block.AsAny().(type) {
		case sdk.BetaTextBlock:
			resp.Message.Parts = append(resp.Message.Parts, llm.Part{Kind: llm.PartText, Text: b.Text})
		case sdk.BetaThinkingBlock:
			resp.Message.Parts = append(resp.Message.Parts, llm.Part{Kind: llm.PartThinking, Text: b.Thinking, Signature: b.Signature, Origin: origin})
		case sdk.BetaRedactedThinkingBlock:
			resp.Message.Parts = append(resp.Message.Parts, llm.Part{Kind: llm.PartThinking, Text: b.Data, Redacted: true, Origin: origin})
		case sdk.BetaToolUseBlock:
			raw := b.JSON.Input.Raw()
			if raw == "" {
				raw = "{}"
			}
			resp.Message.Parts = append(resp.Message.Parts, llm.Part{
				Kind:       llm.PartToolCall,
				ToolCallID: b.ID,
				ToolName:   b.Name,
				ToolInput:  json.RawMessage(raw),
			})
		}
	}
	switch msg.StopReason {
	case sdk.BetaStopReasonEndTurn, sdk.BetaStopReasonStopSequence:
		resp.StopReason = llm.StopEndTurn
	case sdk.BetaStopReasonToolUse:
		resp.StopReason = llm.StopToolUse
	case sdk.BetaStopReasonMaxTokens, sdk.BetaStopReasonModelContextWindowExceeded:
		resp.StopReason = llm.StopMaxTokens
		resp.StopDetail = string(msg.StopReason)
	case sdk.BetaStopReasonRefusal:
		resp.StopReason = llm.StopRefusal
		resp.StopDetail = string(msg.StopDetails.Category)
		if msg.StopDetails.Explanation != "" {
			resp.StopDetail += ": " + msg.StopDetails.Explanation
		}
	case sdk.BetaStopReasonPauseTurn:
		resp.StopReason = llm.StopPause
	default:
		resp.StopReason = llm.StopOther
		resp.StopDetail = string(msg.StopReason)
	}
	return resp
}

func convertUsage(u sdk.BetaUsage) llm.Usage {
	return llm.Usage{
		InputTokens:      int(u.InputTokens),
		OutputTokens:     int(u.OutputTokens),
		CacheReadTokens:  int(u.CacheReadInputTokens),
		CacheWriteTokens: int(u.CacheCreationInputTokens),
	}
}

func retryable(err error) bool {
	var apiErr *sdk.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case 408, 409, 429, 500, 502, 503, 504, 529:
			return true
		}
		return false
	}
	// Mid-stream errors such as overloaded_error arrive without a status.
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "overloaded") || strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "unexpected eof") || strings.Contains(msg, "timeout") ||
		strings.Contains(msg, "broken pipe") || strings.Contains(msg, "read tcp")
}

// connectionDropped reports errors of a broken connection (not of the API).
func connectionDropped(err error) bool {
	var apiErr *sdk.Error
	if errors.As(err, &apiErr) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection reset") || strings.Contains(msg, "unexpected eof") ||
		strings.Contains(msg, "broken pipe") || strings.Contains(msg, "read tcp")
}

func (p *Provider) wrapError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *sdk.Error
	if errors.As(err, &apiErr) {
		msg := apiErr.Error()
		if apiErr.StatusCode == 401 {
			msg = "authentication failed: run `ant auth login` or set ANTHROPIC_API_KEY"
		}
		return &llm.APIError{Provider: p.id, Status: apiErr.StatusCode, Message: msg, Retryable: retryable(err)}
	}
	return &llm.APIError{Provider: p.id, Message: err.Error(), Retryable: retryable(err)}
}

// Models lists the Claude models the account can use, with their context
// window and output limit, through the Models API.
func (p *Provider) Models(ctx context.Context) ([]llm.ModelInfo, error) {
	var out []llm.ModelInfo
	iter := p.client.Models.ListAutoPaging(ctx, sdk.ModelListParams{})
	for iter.Next() {
		m := iter.Current()
		out = append(out, llm.ModelInfo{Provider: p.id, ID: m.ID, Name: m.DisplayName,
			ContextWindow: int(m.MaxInputTokens), MaxOutput: int(m.MaxTokens)})
	}
	if err := iter.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
