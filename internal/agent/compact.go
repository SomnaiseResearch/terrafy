package agent

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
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
	if err != nil && contextOverflow(err) && ctx.Err() == nil {
		// Too large to summarize: summarize it with the largest tool
		// outputs cut down (the summary is all that remains anyway).
		req.Messages, _ = shrinkToolResults(msgs, 2, estimateAll(msgs)/2, func(id, _ string) string { return "" })
		resp, err = opts.Provider.Stream(ctx, req, func(llm.Event) {})
	}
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
	a.ctxMsgs = 1
	a.mu.Unlock()
	if opts.Recorder != nil {
		_ = opts.Recorder.RecordCompaction(summary)
	}
	a.emit(Event{Kind: EvCompaction, Text: "Conversation compacted", ContextTokens: len(summary) / 4, ContextWindow: opts.Model.ContextWindow})
	return nil
}

// compactReserve is room the compaction request needs beyond the history:
// its prompt and the summary it writes (MaxTokens 16000).
const compactReserve = 20000

func (a *Agent) maybeCompact(ctx context.Context) error {
	a.mu.Lock()
	window := a.opts.Model.ContextWindow
	estimate := a.contextEstimate()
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
	if window <= 0 || estimate == 0 || n < 4 {
		return nil
	}
	limit := threshold * float64(window)
	reserve := compactReserve
	if window < 4*compactReserve {
		reserve = window / 4
	}
	limit = min(limit, float64(window-reserve))
	if float64(estimate) < limit {
		return nil
	}
	return a.Compact(ctx, "")
}

// contextEstimate is the size of the next request: what the last one used,
// plus the messages added since (tool results can be large). Call with
// a.mu held.
func (a *Agent) contextEstimate() int {
	est := a.lastCtx
	from := min(a.ctxMsgs, len(a.history))
	for _, m := range a.history[from:] {
		est += messageTokens(m)
	}
	return est
}

// contextOverflowRE matches the errors providers return when a request
// does not fit the model's context window.
var contextOverflowRE = regexp.MustCompile(`(?i)prompt is too long|maximum context length|context[ _]length|context window|too many (input )?tokens|exceeds the maximum`)

func contextOverflow(err error) bool { return err != nil && contextOverflowRE.MatchString(err.Error()) }

func estimateAll(ms []llm.Message) int {
	n := 0
	for _, m := range ms {
		n += messageTokens(m)
	}
	return n
}

// shrinkToolResults cuts the largest tool outputs, outside the last keep
// messages, to short stubs until about target tokens are freed. archive
// stores an original and returns the key its stub names ("" for none). It
// returns the new messages and the tokens freed.
func shrinkToolResults(h []llm.Message, keep, target int, archive func(callID, text string) string) ([]llm.Message, int) {
	type ref struct{ msg, part, size int }
	var refs []ref
	for i := 0; i < len(h)-keep; i++ {
		for j, p := range h[i].Parts {
			if p.Kind == llm.PartToolResult && len(p.Text) > 2000 {
				refs = append(refs, ref{i, j, len(p.Text)})
			}
		}
	}
	sort.Slice(refs, func(x, y int) bool { return refs[x].size > refs[y].size })
	out := append([]llm.Message(nil), h...)
	freed := 0
	for _, r := range refs {
		if freed >= target {
			break
		}
		parts := append([]llm.Part(nil), out[r.msg].Parts...)
		stub := fmt.Sprintf("[output removed to fit the context window (%d characters)]", r.size)
		if key := archive(parts[r.part].ToolCallID, parts[r.part].Text); key != "" {
			stub = fmt.Sprintf("[output removed to fit the context window (%d characters); context op=recall id=%s restores it]", r.size, key)
		}
		freed += estimateTokens(parts[r.part].Text) - estimateTokens(stub)
		parts[r.part].Text = stub
		out[r.msg] = llm.Message{Role: out[r.msg].Role, Parts: parts}
	}
	return out, freed
}

// shrinkForWindow applies shrinkToolResults to the history, archiving the
// originals for recall, and returns the tokens freed.
func (a *Agent) shrinkForWindow() int {
	a.mu.Lock()
	h, freed := shrinkToolResults(a.history, 1, max(a.contextEstimate()/3, 1), func(id, text string) string {
		return a.archiveLocked("overflow-"+id, text)
	})
	if freed <= 0 {
		a.mu.Unlock()
		return 0
	}
	a.history = h
	a.lastCtx = max(a.lastCtx-freed, 0)
	rec := a.opts.Recorder
	snapshot := append([]llm.Message(nil), h...)
	a.mu.Unlock()
	if r, ok := rec.(interface{ RecordHistory([]llm.Message) error }); ok {
		_ = r.RecordHistory(snapshot)
	}
	return freed
}
