package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"sort"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// Context management modes.
const (
	// ContextSelf lets the model manage its own context (meter plus the
	// context tool), with compaction only as an emergency brake.
	ContextSelf = "self"
	// ContextAuto compacts automatically at a fixed threshold.
	ContextAuto = "auto"
	// ContextOff never edits the history.
	ContextOff = "off"
)

// selfModePrompt is added to the system prompt in self mode. Like the
// Freehand harness, it hands the context to the model without fixed rules.
const selfModePrompt = `# Your context
Your conversation context is yours to manage with the context tool. After every turn ` + brand.Name + ` appends a meter line: turn, context size, cumulative input (cached share) and output tokens, cost, elapsed time. Good context management reduces overhead and removes what is no longer relevant, for example large tool outputs you have already used (file dumps, plan output, scan reports) or finished subtasks and dead ends, which you can summarize. Keep what you still need: requirements, decisions, the current state of what you are editing, unresolved errors. Use outline to see your context with sizes. Removed content is archived: recall brings it back by id when you need it again. Edits take effect after the current turn. How and when you manage it is up to you.`

// ContextEdit is a change the model requested to its own history.
type ContextEdit struct {
	Op       string `json:"op"`
	Messages []int  `json:"messages,omitempty"`
	Note     string `json:"note,omitempty"`
	From     int    `json:"from,omitempty"`
	To       int    `json:"to,omitempty"`
	Summary  string `json:"summary,omitempty"`
	ID       string `json:"id,omitempty"`
}

func estimateTokens(s string) int { return (len(s) + 3) / 4 }

func messageTokens(m llm.Message) int {
	n := 4
	for _, p := range m.Parts {
		n += estimateTokens(p.Text) + estimateTokens(string(p.ToolInput)) + 4
	}
	return n
}

// meterLine renders the status line appended after each turn.
func (a *Agent) meterLine(extra []llm.Part) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ctxTokens := a.lastCtx
	for _, p := range extra {
		ctxTokens += estimateTokens(p.Text)
	}
	window := a.opts.Model.ContextWindow
	pct := ""
	if window > 0 {
		pct = fmt.Sprintf(" (%d%% of %s)", ctxTokens*100/window, compactNumber(window))
	}
	in := a.total.InputTokens + a.total.CacheReadTokens + a.total.CacheWriteTokens
	cost := "n/a"
	if a.opts.Model.PriceKnown || a.opts.Model.InputPrice > 0 {
		cost = fmt.Sprintf("$%.2f", a.cost)
	}
	return fmt.Sprintf("["+brand.Binary+"] turn %d | context %s tokens%s | total in %s (cached %s) out %s | %s | %d min elapsed",
		a.requests, compactNumber(ctxTokens), pct, compactNumber(in), compactNumber(a.total.CacheReadTokens),
		compactNumber(a.total.OutputTokens), cost, int(time.Since(a.started).Minutes()))
}

func compactNumber(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// Outline lists the messages of the history with their size.
func (a *Agent) Outline() string {
	h := a.History()
	var b strings.Builder
	total := 0
	for i, m := range h {
		t := messageTokens(m)
		total += t
		fmt.Fprintf(&b, "#%d %s ~%s tok: %s\n", i, m.Role, compactNumber(t), describeMessage(m))
	}
	fmt.Fprintf(&b, "\n%d messages, ~%s tokens. Messages #%d and later belong to the current turn and cannot be edited.", len(h), compactNumber(total), max(len(h)-1, 0))
	return b.String()
}

func describeMessage(m llm.Message) string {
	var parts []string
	for _, p := range m.Parts {
		switch p.Kind {
		case llm.PartText:
			t := strings.Join(strings.Fields(p.Text), " ")
			if len(t) > 90 {
				t = t[:90] + "..."
			}
			parts = append(parts, fmt.Sprintf("text %q", t))
		case llm.PartThinking:
			parts = append(parts, "thinking")
		case llm.PartToolCall:
			parts = append(parts, "call "+p.ToolName+" "+shortInput(p.ToolInput))
		case llm.PartToolResult:
			status := ""
			if p.IsError {
				status = " error"
			}
			parts = append(parts, fmt.Sprintf("result %s%s (%s tok)", p.ToolName, status, compactNumber(estimateTokens(p.Text))))
		}
	}
	return strings.Join(parts, "; ")
}

func shortInput(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"path", "command", "pattern", "dir", "resource", "type", "query", "op"} {
		if v, ok := m[k].(string); ok {
			if len(v) > 60 {
				v = v[:60] + "..."
			}
			return k + "=" + v
		}
	}
	return ""
}

// QueueEdit validates an edit and schedules it for the end of the turn.
func (a *Agent) QueueEdit(e ContextEdit) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := len(a.history)
	// The last message is the assistant turn that called the tool; its
	// results are not in the history yet.
	limit := n - 1
	switch e.Op {
	case "prune":
		if len(e.Messages) == 0 {
			return "", fmt.Errorf("prune needs messages: the indexes of messages whose tool outputs should be replaced")
		}
		freed := 0
		for _, i := range e.Messages {
			if i < 0 || i >= limit {
				return "", fmt.Errorf("message #%d cannot be edited (valid: 0 to %d)", i, limit-1)
			}
			for _, p := range a.history[i].Parts {
				if p.Kind == llm.PartToolResult {
					freed += estimateTokens(p.Text)
				}
			}
		}
		if freed == 0 {
			return "", fmt.Errorf("the given messages contain no tool outputs; use summarize for text")
		}
		a.pending = append(a.pending, e)
		return fmt.Sprintf("Queued: tool outputs in %d messages will be replaced by your note after this turn (about %s tokens freed).", len(e.Messages), compactNumber(freed)), nil
	case "summarize":
		if strings.TrimSpace(e.Summary) == "" {
			return "", fmt.Errorf("summarize needs a summary")
		}
		if e.From < 0 || e.To < e.From || e.To >= limit {
			return "", fmt.Errorf("invalid range #%d to #%d (valid: 0 to %d)", e.From, e.To, limit-1)
		}
		// Summaries are applied from the back with the indexes as given:
		// two that overlap would replace the wrong messages.
		for _, q := range a.pending {
			if q.Op == "summarize" && e.From <= q.To && q.From <= e.To {
				return "", fmt.Errorf("messages #%d to #%d overlap the summary already queued for #%d to #%d; summarize one range that covers both", e.From, e.To, q.From, q.To)
			}
		}
		freed := 0
		for i := e.From; i <= e.To; i++ {
			freed += messageTokens(a.history[i])
		}
		a.pending = append(a.pending, e)
		return fmt.Sprintf("Queued: messages #%d to #%d (about %s tokens) will be replaced by your summary after this turn.", e.From, e.To, compactNumber(freed-estimateTokens(e.Summary))), nil
	}
	return "", fmt.Errorf("unknown op %q (use outline, prune, summarize or recall)", e.Op)
}

// archiveLocked stores content for recall under a key not used yet (tool
// call ids repeat with servers that send none, summary ids after a
// resume) and records it in the session. Call with a.mu held.
func (a *Agent) archiveLocked(key, text string) string {
	if a.archive == nil {
		a.archive = map[string]string{}
	}
	id := key
	for n := 2; ; n++ {
		if old, used := a.archive[id]; !used || old == text {
			break
		}
		id = fmt.Sprintf("%s-%d", key, n)
	}
	a.archive[id] = text
	if r, ok := a.opts.Recorder.(interface{ RecordArchive(id, text string) error }); ok {
		_ = r.RecordArchive(id, text)
	}
	return id
}

// SetArchive restores archived content of a resumed session.
func (a *Agent) SetArchive(archive map[string]string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.archive == nil {
		a.archive = map[string]string{}
	}
	for k, v := range archive {
		a.archive[k] = v
	}
	// New summary ids continue after the restored ones.
	for k := range archive {
		var n int
		if _, err := fmt.Sscanf(k, "summary-%d", &n); err == nil && n > a.sumSeq {
			a.sumSeq = n
		}
	}
}

// Recall returns archived content: a pruned tool output (by tool call id)
// or the messages a summary replaced (by summary id).
func (a *Agent) Recall(id string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	text, ok := a.archive[id]
	if !ok {
		var ids []string
		for k := range a.archive {
			ids = append(ids, k)
		}
		sort.Strings(ids)
		if len(ids) > 20 {
			ids = append(ids[:20], "...")
		}
		return "", fmt.Errorf("nothing archived under %q (archived: %s)", id, strings.Join(ids, ", "))
	}
	return text, nil
}

// transcript renders messages as plain text for the archive.
func transcript(ms []llm.Message) string {
	var b strings.Builder
	for _, m := range ms {
		for _, p := range m.Parts {
			switch p.Kind {
			case llm.PartText:
				fmt.Fprintf(&b, "[%s] %s\n", m.Role, p.Text)
			case llm.PartToolCall:
				fmt.Fprintf(&b, "[tool call %s] %s %s\n", p.ToolCallID, p.ToolName, string(p.ToolInput))
			case llm.PartToolResult:
				fmt.Fprintf(&b, "[tool result %s]\n%s\n", p.ToolCallID, p.Text)
			}
		}
	}
	return b.String()
}

// applyPendingEdits applies queued edits to the history. It runs after the
// tool results of the turn are appended, so the current turn stays intact.
func (a *Agent) applyPendingEdits() {
	a.mu.Lock()
	edits := a.pending
	a.pending = nil
	if len(edits) == 0 {
		a.mu.Unlock()
		return
	}
	h := append([]llm.Message(nil), a.history...)
	before := 0
	for _, m := range h {
		before += messageTokens(m)
	}
	firstEdit := len(h)
	// Prunes keep indexes stable, so they go first.
	for _, e := range edits {
		if e.Op != "prune" {
			continue
		}
		note := strings.TrimSpace(e.Note)
		if note == "" {
			note = "output removed by the agent to save context"
		}
		for _, i := range e.Messages {
			if i >= len(h) {
				continue
			}
			parts := append([]llm.Part(nil), h[i].Parts...)
			for j, p := range parts {
				if p.Kind == llm.PartToolResult && !strings.HasPrefix(p.Text, "[pruned: ") {
					id := a.archiveLocked(p.ToolCallID, p.Text)
					parts[j].Text = "[pruned: " + note + " · context op=recall id=" + id + " restores it]"
				}
			}
			h[i] = llm.Message{Role: h[i].Role, Parts: parts}
			firstEdit = min(firstEdit, i)
		}
	}
	// Summaries change indexes: apply from the back.
	var sums []ContextEdit
	for _, e := range edits {
		if e.Op == "summarize" {
			sums = append(sums, e)
		}
	}
	sort.Slice(sums, func(i, j int) bool { return sums[i].From > sums[j].From })
	for _, e := range sums {
		if e.To >= len(h) {
			continue
		}
		a.sumSeq++
		id := a.archiveLocked(fmt.Sprintf("summary-%d", a.sumSeq), transcript(h[e.From:e.To+1]))
		summary := llm.UserText("<context-summary id=\"" + id + "\">\n" + strings.TrimSpace(e.Summary) + "\n(context op=recall id=" + id + " restores the original messages as text)\n</context-summary>")
		h = append(append(append([]llm.Message(nil), h[:e.From]...), summary), h[e.To+1:]...)
		firstEdit = min(firstEdit, e.From)
	}
	h = normalize(h)
	// Thinking blocks after an edit point are bound to the old prefix.
	// Providers drop them (Claude with drop_block); strip the older ones so
	// they are not resent forever. The newest assistant turn keeps its own.
	lastAssistant := -1
	for i := len(h) - 1; i >= 0; i-- {
		if h[i].Role == llm.RoleAssistant {
			lastAssistant = i
			break
		}
	}
	for i := firstEdit; i < len(h) && i < lastAssistant; i++ {
		if h[i].Role != llm.RoleAssistant {
			continue
		}
		var kept []llm.Part
		for _, p := range h[i].Parts {
			if p.Kind != llm.PartThinking {
				kept = append(kept, p)
			}
		}
		h[i] = llm.Message{Role: h[i].Role, Parts: kept}
	}
	after := 0
	for _, m := range h {
		after += messageTokens(m)
	}
	// The estimate before the edit, minus what it freed, covers the whole
	// edited history from now on.
	estimate := a.contextEstimate()
	a.history = h
	freed := before - after
	a.lastCtx = max(estimate-freed, 0)
	a.ctxMsgs = len(h)
	rec := a.opts.Recorder
	snapshot := append([]llm.Message(nil), h...)
	a.mu.Unlock()
	if r, ok := rec.(interface{ RecordHistory([]llm.Message) error }); ok {
		_ = r.RecordHistory(snapshot)
	}
	a.emit(Event{Kind: EvNotice, Level: LevelInfo, Text: fmt.Sprintf("The agent edited its context: about %s tokens freed.", compactNumber(freed))})
}

// normalize restores the invariants providers require after edits:
// alternating roles, tool results directly after their calls and first in
// their message, and a user message first.
func normalize(h []llm.Message) []llm.Message {
	var out []llm.Message
	for _, m := range h {
		if len(m.Parts) == 0 {
			continue
		}
		if len(out) > 0 && out[len(out)-1].Role == m.Role {
			last := &out[len(out)-1]
			last.Parts = append(append([]llm.Part(nil), last.Parts...), m.Parts...)
			continue
		}
		out = append(out, llm.Message{Role: m.Role, Parts: append([]llm.Part(nil), m.Parts...)})
	}
	if len(out) > 0 && out[0].Role == llm.RoleAssistant {
		out = append([]llm.Message{llm.UserText("Continue.")}, out...)
	}
	for i := range out {
		if out[i].Role != llm.RoleUser {
			continue
		}
		valid := map[string]bool{}
		if i > 0 {
			for _, c := range out[i-1].ToolCalls() {
				valid[c.ToolCallID] = true
			}
		}
		var results, rest []llm.Part
		for _, p := range out[i].Parts {
			if p.Kind == llm.PartToolResult {
				if valid[p.ToolCallID] {
					results = append(results, p)
				}
				continue
			}
			rest = append(rest, p)
		}
		out[i].Parts = append(results, rest...)
		if len(out[i].Parts) == 0 {
			out[i].Parts = []llm.Part{{Kind: llm.PartText, Text: "Continue."}}
		}
	}
	return sanitize(out)
}

// ContextTool exposes self-management to the model.
type ContextTool struct{ agent *Agent }

// ContextTool returns the context tool bound to this agent.
func (a *Agent) ContextTool() tools.Tool { return ContextTool{agent: a} }

func (ContextTool) Name() string { return "context" }
func (ContextTool) Description() string {
	return "Manage your own conversation context. op=outline lists every message with its index, content and size. " +
		"op=prune replaces the tool outputs of the given messages with your note (the calls stay, so keep the note informative). " +
		"op=summarize replaces messages from..to (inclusive) with your summary. op=recall id=... brings back an archived tool output or the " +
		"messages behind a summary, so nothing you remove is lost. Edits apply after the current turn; the current turn cannot be edited."
}
func (ContextTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"op":{"type":"string","enum":["outline","prune","summarize","recall"]},
"id":{"type":"string","description":"recall: the id from a pruned note or a summary"},
"messages":{"type":"array","items":{"type":"integer"},"description":"prune: message indexes whose tool outputs to replace"},
"note":{"type":"string","description":"prune: what the removed outputs contained that is still worth knowing"},
"from":{"type":"integer","description":"summarize: first message index"},
"to":{"type":"integer","description":"summarize: last message index (inclusive)"},
"summary":{"type":"string","description":"summarize: replacement text with everything you still need"}},
"required":["op"],"additionalProperties":false}`)
}
func (ContextTool) Kind() tools.Kind { return tools.KindMeta }
func (ContextTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	return tools.Action{Tool: "context", Kind: tools.KindMeta, Risk: tools.RiskSafe, Summary: "Manage context"}, nil
}

func (t ContextTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var e ContextEdit
	if err := tools.Decode(input, &e); err != nil {
		return tools.Errorf("%v", err)
	}
	if e.Op == "outline" {
		out := t.agent.Outline()
		return &tools.Result{Content: out, Summary: "context outline"}
	}
	if e.Op == "recall" {
		text, err := t.agent.Recall(e.ID)
		if err != nil {
			return tools.Errorf("%v", err)
		}
		return &tools.Result{Content: env.Limit(text), Summary: "recalled " + e.ID}
	}
	msg, err := t.agent.QueueEdit(e)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	return &tools.Result{Content: msg, Summary: e.Op + " queued"}
}
