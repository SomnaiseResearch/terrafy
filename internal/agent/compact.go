package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/llm"
)

const compactPrompt = `Summarize this conversation so that you can continue the work with only your summary. Write it for yourself, not for the user. Include:
1. The user's goal and every explicit requirement or decision (regions, naming, versions, constraints, what must not change).
2. The current state: files created or changed (paths), Terraform resources and module addresses involved, provider versions in use.
3. What was verified and how (validate, plan results, scan findings and their status), and what is still unverified.
4. Open problems, errors you were working on, and the exact next steps.
5. Anything the user asked you not to do.
Be specific and keep identifiers exact. Do not invent anything.`

// Compact summarizes the history into a single message and replaces it.
func (a *Agent) Compact(ctx context.Context, instructions string) error {
	h := a.History()
	if len(h) < 2 {
		return nil
	}
	a.emit(Event{Kind: EvCompaction, Text: "Compacting the conversation"})
	prompt := compactPrompt
	if instructions != "" {
		prompt += "\n\nAlso follow these instructions for the summary: " + instructions
	}
	msgs := append(append([]llm.Message(nil), h...), llm.UserText(prompt))
	// Tool results must directly follow their calls; a trailing user
	// message with results plus our prompt is fine because both are user
	// content, so merge them.
	if n := len(msgs); n >= 2 && msgs[n-2].Role == llm.RoleUser {
		merged := msgs[n-2]
		merged.Parts = append(append([]llm.Part(nil), merged.Parts...), msgs[n-1].Parts...)
		msgs = append(msgs[:n-2], merged)
	}
	a.mu.Lock()
	opts := a.opts
	a.mu.Unlock()
	// Same tools, system prompt, effort and thinking display as the main
	// loop: the request then shares the cached prefix and the conversation
	// is read from the cache. Providers also reject tool blocks in messages
	// when the request defines no tools.
	req := &llm.Request{
		Model:        opts.Model.ID,
		System:       opts.System,
		Messages:     msgs,
		Tools:        opts.Tools.Specs(opts.ToolFilter),
		MaxTokens:    16000,
		Effort:       opts.Effort,
		ShowThinking: opts.ShowThinking,
		SessionID:    opts.SessionID,
	}
	resp, err := opts.Provider.Stream(ctx, req, func(llm.Event) {})
	if err != nil {
		return err
	}
	summary := strings.TrimSpace(resp.Message.Text())
	if summary == "" {
		return fmt.Errorf("the model returned an empty summary")
	}
	cost := llm.Cost(opts.Model, resp.Usage)
	a.mu.Lock()
	a.total.Add(resp.Usage)
	a.cost += cost
	a.history = []llm.Message{llm.UserText("This session continues from an earlier conversation that was compacted to save context. Here is the summary:\n\n<summary>\n" + summary + "\n</summary>\n\nContinue the work from where it stopped. Re-read files before editing them.")}
	a.lastCtx = len(summary) / 4
	a.mu.Unlock()
	if opts.Recorder != nil {
		_ = opts.Recorder.RecordCompaction(summary)
	}
	a.emit(Event{Kind: EvCompaction, Text: "Conversation compacted", ContextTokens: len(summary) / 4, ContextWindow: opts.Model.ContextWindow})
	return nil
}

func (a *Agent) maybeCompact(ctx context.Context) error {
	a.mu.Lock()
	window := a.opts.Model.ContextWindow
	last := a.lastCtx
	threshold := a.opts.CompactAt
	mode := a.opts.ContextMode
	n := len(a.history)
	a.mu.Unlock()
	if mode == ContextOff {
		return nil
	}
	if mode == ContextSelf {
		// The model manages its context; compaction is only the emergency brake.
		threshold = max(threshold, 0.95)
	}
	if window <= 0 || last == 0 || n < 4 {
		return nil
	}
	if float64(last) < threshold*float64(window) {
		return nil
	}
	return a.Compact(ctx, "")
}
