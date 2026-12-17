package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/permission"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// Options configures an agent.
type Options struct {
	Provider llm.Provider
	Model    llm.ModelInfo
	// GoalProvider and GoalModel, when set, judge goals instead of the main
	// model: an independent check by a second model, which sees a plain
	// transcript of the session.
	GoalProvider llm.Provider
	GoalModel    llm.ModelInfo
	Tools        *tools.Registry
	Perms        *permission.Engine
	Approver     Approver
	Hooks        Hooks
	Gate         Gate
	Recorder     Recorder
	Env          *tools.Env

	System          []llm.SystemBlock
	Effort          string
	ShowThinking    bool
	MaxTurns        int
	MaxOutputTokens int
	// CompactAt is the share of the context window that triggers compaction.
	CompactAt float64
	// GateRounds bounds how often the gate sends the agent back.
	GateRounds int
	// Nested marks a sub-agent: its edits belong to the parent's turn, so
	// it does not start an /undo checkpoint of its own.
	Nested bool
	// ToolFilter limits the tools offered to the model (subagents).
	ToolFilter func(tools.Tool) bool
	// ToolMode is ToolsAuto (default), ToolsAll or ToolsCore: whether a
	// model with a small context window gets the core tools only.
	ToolMode  string
	SessionID string
	// ContextMode is ContextSelf, ContextAuto or ContextOff.
	ContextMode string
}

// Agent is one conversation.
type Agent struct {
	opts    Options
	emitter atomic.Pointer[func(Event)]

	mu      sync.Mutex
	history []llm.Message
	// loadedTools are tools beyond the core ones that the model loaded
	// with tool_search or called by name, in compact mode.
	loadedTools map[string]bool
	// toolImages holds the images tool calls returned, by call id, until
	// the results go into the conversation.
	toolImages map[string][]llm.Part
	total      llm.Usage
	cost       float64
	lastCtx    int
	// ctxMsgs is the number of history messages lastCtx covers; messages
	// after it (tool results since the last request) are estimated.
	ctxMsgs   int
	running   bool
	changed   map[string]bool
	gateRound int
	// gateFailed holds the files of the last failed gate check of this
	// turn: they are checked again until the gate passes.
	gateFailed []string
	// gateRelayed is set once the notes of a passing gate went to the
	// model in this turn.
	gateRelayed bool
	// halted is set when a hook ends the turn.
	halted     bool
	haltReason string
	pending    []ContextEdit
	goal       *Goal
	archive    map[string]string // pruned outputs and summarized messages, for recall
	sumSeq     int
	requests   int
	started    time.Time
	reminders  []string
}

// New creates an agent. emit receives every event; it must not block for long.
func New(opts Options, emit func(Event)) *Agent {
	if opts.MaxTurns <= 0 {
		opts.MaxTurns = 200
	}
	if opts.CompactAt <= 0 || opts.CompactAt >= 1 {
		opts.CompactAt = 0.8
	}
	if opts.GateRounds <= 0 {
		opts.GateRounds = 3
	}
	if emit == nil {
		emit = func(Event) {}
	}
	if opts.ContextMode == "" {
		opts.ContextMode = ContextSelf
	}
	a := &Agent{opts: opts, changed: map[string]bool{}, started: time.Now()}
	a.emitter.Store(&emit)
	if opts.Env != nil {
		env := *opts.Env
		env.Emit = func(p tools.Progress) {
			a.emit(Event{Kind: EvToolProgress, CallID: p.CallID, Text: p.Text})
		}
		a.opts.Env = &env
	}
	return a
}

// History returns a copy of the conversation.
func (a *Agent) History() []llm.Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]llm.Message(nil), a.history...)
}

// SetHistory replaces the conversation (used when resuming a session).
func (a *Agent) SetHistory(h []llm.Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.history = sanitize(h)
}

// Usage returns the total usage, cost and the size of the last context.
func (a *Agent) Usage() (llm.Usage, float64, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.total, a.cost, a.lastCtx
}

// Changed returns the files changed in the current or last turn, sorted.
func (a *Agent) Changed() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]string, 0, len(a.changed))
	for f := range a.changed {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// Requests returns the number of model requests in this conversation.
func (a *Agent) Requests() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.requests
}

// Model returns the model metadata.
func (a *Agent) Model() llm.ModelInfo { return a.opts.Model }

// SetModel switches provider and model for the next request.
func (a *Agent) SetModel(p llm.Provider, m llm.ModelInfo) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opts.Provider = p
	a.opts.Model = m
}

// SetEffort changes the reasoning effort.
func (a *Agent) SetEffort(e string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opts.Effort = e
}

// Effort returns the current effort.
func (a *Agent) Effort() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opts.Effort
}

// Env returns the tool environment.
func (a *Agent) Env() *tools.Env { return a.opts.Env }

// Notice shows an informational note in the interface, from outside a turn
// (a background shell that ended, for example).
func (a *Agent) Notice(text string) {
	a.emit(Event{Kind: EvNotice, Level: LevelInfo, Text: text})
}

// Remind queues a note that is attached to the next user message. It keeps
// the system prompt (and with it the prompt cache) unchanged.
func (a *Agent) Remind(text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reminders = append(a.reminders, text)
}

func (a *Agent) takeReminders() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.reminders) == 0 {
		return ""
	}
	s := "<system-reminder>\n" + reminderTagRE.ReplaceAllString(strings.Join(a.reminders, "\n"), "&lt;$1") + "\n</system-reminder>\n\n"
	a.reminders = nil
	return s
}

// reminderTagRE finds system-reminder tags inside reminder text: the output
// of a command the user ran (!cat file) must not close the reminder and
// speak with its authority.
var reminderTagRE = regexp.MustCompile(`(?i)<(/?\s*system-reminder)`)

// SetContextMode switches context management (self, auto or off).
func (a *Agent) SetContextMode(mode string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opts.ContextMode = mode
}

// SetGate replaces the quality gate (nil disables it).
func (a *Agent) SetGate(g Gate) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opts.Gate = g
}

// gate returns the current quality gate; /gate may change it while a
// turn runs.
func (a *Agent) gate() Gate {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opts.Gate
}

func (a *Agent) contextMode() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opts.ContextMode
}

// Approver returns the current approver.
func (a *Agent) Approver() Approver {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opts.Approver
}

// System returns the system prompt blocks.
func (a *Agent) System() []llm.SystemBlock {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opts.System
}

// Tools returns the tool registry.
func (a *Agent) Tools() *tools.Registry { return a.opts.Tools }

// SetApprover sets who answers permission prompts.
func (a *Agent) SetApprover(ap Approver) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opts.Approver = ap
}

// SetEmitter replaces the event sink.
func (a *Agent) SetEmitter(emit func(Event)) {
	if emit == nil {
		emit = func(Event) {}
	}
	a.emitter.Store(&emit)
}

// emit sends an event to the current sink.
func (a *Agent) emit(e Event) {
	if fn := a.emitter.Load(); fn != nil {
		(*fn)(e)
	}
}

// SetSystem replaces the system prompt (only between turns).
func (a *Agent) SetSystem(sys []llm.SystemBlock) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opts.System = sys
}

// Busy reports whether a request is running.
func (a *Agent) Busy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.running
}

// Clear starts a fresh conversation.
func (a *Agent) Clear() {
	a.mu.Lock()
	a.history = nil
	a.lastCtx = 0
	a.ctxMsgs = 0
	a.changed = map[string]bool{}
	// Everything that belonged to the old conversation goes too: a goal
	// would judge the next, unrelated prompt; reminders, pending context
	// edits and archived ids refer to messages that no longer exist.
	a.goal = nil
	a.reminders = nil
	a.pending = nil
	a.archive = map[string]string{}
	a.gateRound = 0
	a.gateFailed = nil
	a.gateRelayed = false
	rec := a.opts.Recorder
	a.mu.Unlock()
	// A resumed session starts from the cleared state, not the old talk.
	if r, ok := rec.(interface{ RecordHistory([]llm.Message) error }); ok {
		_ = r.RecordHistory([]llm.Message{})
	}
}

// ErrBusy is returned when Run is called while the agent is running.
var ErrBusy = errors.New("the agent is already working on a request")

// Run processes one user message until the model finishes.
func (a *Agent) Run(ctx context.Context, prompt string, images ...llm.Part) error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return ErrBusy
	}
	a.running = true
	a.gateRound = 0
	a.gateFailed = nil
	a.gateRelayed = false
	a.changed = map[string]bool{}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.running = false
		a.mu.Unlock()
	}()

	if !a.opts.Nested && a.opts.Env != nil && a.opts.Env.Checkpoints != nil {
		a.opts.Env.Checkpoints.BeginTurn()
		// The Terraform files as the turn finds them: virtual plans and the
		// destroy check compare with this even when the shell moves or
		// deletes files.
		if a.opts.Env.Root != "" {
			a.opts.Env.Checkpoints.SnapshotTree(a.opts.Env.Root)
		}
	}
	text := prompt
	if a.opts.Hooks != nil {
		hr := a.opts.Hooks.UserPromptSubmit(ctx, prompt)
		a.showHookMessages(hr)
		if hr.Decision == HookBlock || hr.Decision == HookDeny || hr.Halt {
			a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: "A hook blocked the prompt: " + hr.Reason})
			a.emit(Event{Kind: EvTurnEnd, StopReason: llm.StopOther})
			return nil
		}
		if hr.Context != "" {
			text += "\n\n<hook-context>\n" + hr.Context + "\n</hook-context>"
		}
	}
	msg := llm.UserText(a.takeReminders() + text)
	msg.Parts = append(msg.Parts, images...)
	a.append(msg)
	if err := a.loop(ctx); err != nil {
		return err
	}
	return a.pursueGoal(ctx)
}

// DropImages replaces the images in the conversation with a short note and
// reports how many there were. After a model refused an image, every later
// request would send it again.
func (a *Agent) DropImages() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for i, m := range a.history {
		var parts []llm.Part
		changed := false
		for _, p := range m.Parts {
			if p.Kind == llm.PartImage {
				n++
				changed = true
				parts = append(parts, llm.Part{Kind: llm.PartText, Text: "[an image was attached here; the model could not read it]"})
				continue
			}
			parts = append(parts, p)
		}
		if changed {
			a.history[i] = llm.Message{Role: m.Role, Parts: parts}
		}
	}
	return n
}

// Continue resumes the loop without a new user message, e.g. after an error.
func (a *Agent) Continue(ctx context.Context) error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return ErrBusy
	}
	a.running = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.running = false
		a.mu.Unlock()
	}()
	h := a.History()
	if len(h) == 0 {
		return nil
	}
	if h[len(h)-1].Role == llm.RoleAssistant {
		a.append(llm.UserText("Continue."))
	}
	return a.loop(ctx)
}

func (a *Agent) append(m llm.Message) {
	a.mu.Lock()
	a.history = append(a.history, m)
	a.mu.Unlock()
	if a.opts.Recorder != nil {
		_ = a.opts.Recorder.RecordMessage(m)
	}
}

func (a *Agent) loop(ctx context.Context) error {
	stopHookActive := false
	for turn := 0; turn < a.opts.MaxTurns; turn++ {
		if err := ctx.Err(); err != nil {
			a.emit(Event{Kind: EvTurnEnd, StopReason: llm.StopOther, Text: "interrupted"})
			return nil
		}
		if err := a.maybeCompact(ctx); err != nil {
			a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: "Compaction failed: " + err.Error()})
		}
		a.emit(Event{Kind: EvTurnStart})
		resp, err := a.request(ctx)
		if err != nil && contextOverflow(err) && ctx.Err() == nil {
			// The history no longer fits (a huge tool result, a model with
			// a smaller window): shrink the largest tool outputs, once.
			if freed := a.shrinkForWindow(); freed > 0 {
				a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: fmt.Sprintf("The conversation exceeded the context window; the largest tool outputs were archived (about %s tokens). The agent can recall them.", compactNumber(freed))})
				resp, err = a.request(ctx)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				a.emit(Event{Kind: EvTurnEnd, StopReason: llm.StopOther, Text: "interrupted"})
				return nil
			}
			a.emit(Event{Kind: EvError, Err: err, Text: err.Error()})
			a.emit(Event{Kind: EvTurnEnd, StopReason: llm.StopOther})
			return err
		}
		msg := resp.Message
		a.append(msg)
		a.emit(Event{Kind: EvAssistantDone, Message: &msg, StopReason: resp.StopReason})

		calls := msg.ToolCalls()
		switch resp.StopReason {
		case llm.StopRefusal:
			// Tool calls of a refused turn may be cut off: never run them.
			if len(calls) > 0 {
				a.append(a.failCalls(calls, "The response was stopped by a safety refusal; this tool call was not run."))
			}
			a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: "The model declined to continue (" + resp.StopDetail + ")."})
			a.emit(Event{Kind: EvTurnEnd, StopReason: resp.StopReason})
			return nil
		case llm.StopMaxTokens:
			if len(calls) > 0 {
				a.append(a.failCalls(calls, "Your response hit the output token limit, so this tool call's input may be truncated and it was not run. Split the work into smaller steps (for example several smaller edits instead of one large write)."))
				continue
			}
			a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: "The response hit the output token limit."})
		case llm.StopPause:
			a.append(llm.UserText("Continue."))
			continue
		}

		if len(calls) == 0 {
			if gate := a.gate(); gate != nil {
				// Files that failed the last check are checked again with
				// the new changes, also when the answer changed nothing.
				files := a.gateFiles()
				switch {
				case len(files) > 0 && a.gateRound < a.opts.GateRounds:
					a.gateRound++
					report, pass := safeCheck(ctx, gate, files, a.emit)
					if ctx.Err() != nil {
						a.emit(Event{Kind: EvTurnEnd, StopReason: llm.StopOther, Text: "interrupted"})
						return nil
					}
					a.clearChanged()
					if !pass {
						a.gateFailed = files
						a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: fmt.Sprintf("Quality gate found issues (round %d of %d); "+brand.Name+" keeps working.", a.gateRound, a.opts.GateRounds)})
						a.append(llm.UserText("<quality-gate>\n" + report + "\n</quality-gate>\nFix these findings before you finish. If a finding is intended or a false positive, add a short justification instead (for scanners, an inline skip comment with the reason)."))
						continue
					}
					a.gateFailed = nil
					if report != "" {
						a.emit(Event{Kind: EvNotice, Level: LevelInfo, Text: "Quality gate passed."})
					}
					// Notes the user must hear (a deploy that will fail, a
					// cost, something that was wrong before) get one more
					// step, once per turn.
					if notes := relayNotes(report); len(notes) > 0 && !a.gateRelayed {
						a.gateRelayed = true
						a.append(llm.UserText("<quality-gate>\n" + strings.Join(notes, "\n") + "\n</quality-gate>\nThe quality gate passed, with these notes for the user. " +
							"Tell the user about them in a few sentences. Where a note comes from your own change in this turn and the fix is clear, fix it and say so."))
						continue
					}
				case len(a.gateFailed) > 0:
					a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: "The quality gate still had blocking findings after " + plural(a.opts.GateRounds, "round") + ", and the last changes were not checked. Review the findings above before you apply."})
					a.gateFailed = nil
				}
			}
			if a.opts.Hooks != nil {
				hr := a.opts.Hooks.Stop(ctx, stopHookActive)
				a.showHookMessages(hr)
				if hr.Decision == HookBlock && !hr.Halt && !stopHookActive {
					stopHookActive = true
					a.append(llm.UserText("<stop-hook>\n" + hr.Reason + "\n</stop-hook>"))
					continue
				}
			}
			a.emit(Event{Kind: EvTurnEnd, StopReason: resp.StopReason})
			return nil
		}

		results := a.runTools(ctx, calls)
		// Images (a diagram the read tool opened) follow all tool results
		// in the same message, the order the APIs require.
		results = append(results, a.takeToolImages(results)...)
		if reason, halted := a.takeHalt(); halted {
			a.append(llm.Message{Role: llm.RoleUser, Parts: results})
			a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: "A hook ended the turn: " + reason})
			a.emit(Event{Kind: EvTurnEnd, StopReason: llm.StopOther})
			return nil
		}
		if a.contextMode() == ContextSelf {
			results = append(results, llm.Part{Kind: llm.PartText, Text: a.meterLine(results)})
		}
		a.append(llm.Message{Role: llm.RoleUser, Parts: results})
		a.applyPendingEdits()
		if ctx.Err() != nil {
			a.emit(Event{Kind: EvTurnEnd, StopReason: llm.StopOther, Text: "interrupted"})
			return nil
		}
	}
	a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: "Stopped after " + plural(a.opts.MaxTurns, "model request") + " (max_turns)."})
	a.emit(Event{Kind: EvTurnEnd, StopReason: llm.StopOther})
	return nil
}

func (a *Agent) failCalls(calls []llm.Part, msg string) llm.Message {
	m := llm.Message{Role: llm.RoleUser}
	for _, c := range calls {
		m.Parts = append(m.Parts, llm.Part{Kind: llm.PartToolResult, ToolCallID: c.ToolCallID, ToolName: c.ToolName, Text: msg, IsError: true})
	}
	return m
}

func (a *Agent) request(ctx context.Context) (*llm.Response, error) {
	a.mu.Lock()
	opts := a.opts
	req := &llm.Request{
		Model:        opts.Model.ID,
		System:       opts.System,
		Messages:     append([]llm.Message(nil), a.history...),
		Tools:        opts.Tools.Specs(a.offered()),
		MaxTokens:    opts.MaxOutputTokens,
		Effort:       opts.Effort,
		ShowThinking: opts.ShowThinking,
		SessionID:    opts.SessionID,
	}
	a.requests++
	a.mu.Unlock()

	resp, err := opts.Provider.Stream(ctx, req, func(ev llm.Event) {
		switch ev.Kind {
		case llm.EventTextDelta:
			a.emit(Event{Kind: EvTextDelta, Text: ev.Text})
		case llm.EventThinkingDelta:
			a.emit(Event{Kind: EvThinkingDelta, Text: ev.Text})
		case llm.EventToolCallStart:
			a.emit(Event{Kind: EvToolPending, CallID: ev.ToolCallID, ToolName: ev.ToolName})
		case llm.EventRetry:
			if ev.Restart {
				a.emit(Event{Kind: EvStreamReset})
				a.emit(Event{Kind: EvRetry, Text: fmt.Sprintf("The connection to the model dropped mid-answer; asking again in %s (attempt %d).", ev.Wait, ev.Attempt)})
				return
			}
			a.emit(Event{Kind: EvRetry, Text: fmt.Sprintf("Model API busy, retrying in %s (attempt %d).", ev.Wait, ev.Attempt)})
		}
	})
	if err != nil {
		return nil, err
	}
	cost := llm.Cost(opts.Model, resp.Usage)
	a.mu.Lock()
	a.total.Add(resp.Usage)
	a.cost += cost
	a.lastCtx = resp.Usage.ContextTokens() + resp.Usage.OutputTokens
	a.ctxMsgs = len(a.history) + 1 // the request and the answer appended next
	total, totalCost, lastCtx := a.total, a.cost, a.lastCtx
	a.mu.Unlock()
	if opts.Recorder != nil {
		_ = opts.Recorder.RecordUsage(resp.Model, resp.Usage, cost)
	}
	a.emit(Event{Kind: EvUsage, Usage: resp.Usage, Total: total, Cost: totalCost, ContextTokens: lastCtx, ContextWindow: opts.Model.ContextWindow})
	return resp, nil
}

type callResult struct {
	part llm.Part
}

// runTools executes the calls of one response. Consecutive parallel-safe
// calls run concurrently; everything else runs in order. Permission prompts
// are always sequential.
func (a *Agent) runTools(ctx context.Context, calls []llm.Part) []llm.Part {
	results := make([]llm.Part, len(calls))
	i := 0
	for i < len(calls) {
		if ctx.Err() != nil {
			for j := i; j < len(calls); j++ {
				results[j] = interrupted(calls[j])
			}
			break
		}
		t, ok := a.opts.Tools.Get(calls[i].ToolName)
		ps, isPS := t.(tools.ParallelSafe)
		if !ok || !isPS || !ps.ParallelSafe() {
			results[i] = a.runOne(ctx, calls[i])
			i++
			continue
		}
		// Collect a batch of parallel-safe calls.
		j := i
		for j < len(calls) {
			tj, ok := a.opts.Tools.Get(calls[j].ToolName)
			psj, isPSj := tj.(tools.ParallelSafe)
			if !ok || !isPSj || !psj.ParallelSafe() {
				break
			}
			j++
		}
		type prepared struct {
			idx   int
			ready bool
			res   llm.Part
			input json.RawMessage
			tool  tools.Tool
		}
		batch := make([]prepared, 0, j-i)
		for k := i; k < j; k++ {
			p := prepared{idx: k}
			tool, input, denied := a.authorize(ctx, calls[k])
			if denied != nil {
				p.res = *denied
			} else {
				p.ready, p.tool, p.input = true, tool, input
			}
			batch = append(batch, p)
		}
		var wg sync.WaitGroup
		for bi := range batch {
			if !batch[bi].ready {
				results[batch[bi].idx] = batch[bi].res
				continue
			}
			wg.Add(1)
			go func(p *prepared) {
				defer wg.Done()
				results[p.idx] = a.execute(ctx, calls[p.idx], p.tool, p.input)
			}(&batch[bi])
		}
		wg.Wait()
		i = j
	}
	return results
}

func interrupted(c llm.Part) llm.Part {
	return llm.Part{Kind: llm.PartToolResult, ToolCallID: c.ToolCallID, ToolName: c.ToolName, Text: "Interrupted by the user before this tool ran.", IsError: true}
}

func (a *Agent) runOne(ctx context.Context, call llm.Part) llm.Part {
	tool, input, denied := a.authorize(ctx, call)
	if denied != nil {
		return *denied
	}
	return a.execute(ctx, call, tool, input)
}

func errorPart(call llm.Part, msg string) *llm.Part {
	return &llm.Part{Kind: llm.PartToolResult, ToolCallID: call.ToolCallID, ToolName: call.ToolName, Text: msg, IsError: true}
}

// authorize validates the call, runs pre-tool hooks and checks permissions.
// It returns the tool and the (possibly hook-updated) input, or a result
// part when the call must not run.
func (a *Agent) authorize(ctx context.Context, call llm.Part) (tools.Tool, json.RawMessage, *llm.Part) {
	tool, ok := a.opts.Tools.Get(call.ToolName)
	if ok && (a.opts.ToolFilter == nil || a.opts.ToolFilter(tool)) {
		// A tool the instructions named runs even when it was not loaded;
		// from now on it is offered.
		a.loadTool(call.ToolName)
	}
	if !ok || (a.opts.ToolFilter != nil && !a.opts.ToolFilter(tool)) {
		p := errorPart(call, fmt.Sprintf("Unknown tool %q.", call.ToolName))
		a.emit(Event{Kind: EvToolEnd, CallID: call.ToolCallID, ToolName: call.ToolName, Result: &tools.Result{Content: p.Text, IsError: true, Summary: "unknown tool"}})
		return nil, nil, p
	}
	input := call.ToolInput
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	if !json.Valid(input) {
		msg := fmt.Sprintf(`{"INVALID_JSON": %q}`, string(input))
		a.emit(Event{Kind: EvToolEnd, CallID: call.ToolCallID, ToolName: call.ToolName, Result: &tools.Result{Content: msg, IsError: true, Summary: "invalid input"}})
		return nil, nil, errorPart(call, msg)
	}
	hookDecision, hookReason := HookNone, ""
	if a.opts.Hooks != nil {
		hr := a.opts.Hooks.PreToolUse(ctx, call.ToolName, input)
		a.showHookMessages(hr)
		if len(hr.UpdatedInput) > 0 && json.Valid(hr.UpdatedInput) {
			input = hr.UpdatedInput
		}
		if hr.Halt {
			a.haltTurn(hr.Reason)
		}
		switch hr.Decision {
		case HookDeny, HookBlock:
			msg := "Blocked by a hook: " + hr.Reason
			a.emit(Event{Kind: EvToolEnd, CallID: call.ToolCallID, ToolName: call.ToolName, Result: &tools.Result{Content: msg, IsError: true, Summary: "blocked by hook"}})
			return nil, nil, errorPart(call, msg)
		case HookAllow, HookAsk:
			hookDecision, hookReason = hr.Decision, hr.Reason
		}
		if hr.Halt {
			msg := "Not run: a hook ended the turn. " + hr.Reason
			a.emit(Event{Kind: EvToolEnd, CallID: call.ToolCallID, ToolName: call.ToolName, Result: &tools.Result{Content: msg, IsError: true, Summary: "turn ended by hook"}})
			return nil, nil, errorPart(call, msg)
		}
	}
	env := a.opts.Env.WithCall(call.ToolCallID)
	action, err := safeDescribe(tool, env, input)
	if err != nil {
		msg := err.Error()
		a.emit(Event{Kind: EvToolEnd, CallID: call.ToolCallID, ToolName: call.ToolName, Input: input, Result: &tools.Result{Content: msg, IsError: true, Summary: "invalid input"}})
		return nil, nil, errorPart(call, msg)
	}
	verdict := permission.Verdict{Decision: permission.Allow}
	if a.opts.Perms != nil {
		verdict = a.opts.Perms.Check(action)
	}
	switch {
	case hookDecision == HookAllow && verdict.Decision == permission.Ask && !a.touchesSecrets(action):
		// A hook's approval answers the question the user would be asked,
		// nothing more: refusals stay, and so do questions about secrets.
		verdict = permission.Verdict{Decision: permission.Allow, Reason: "approved by a hook"}
	case hookDecision == HookAsk && verdict.Decision == permission.Allow:
		// A hook may make the user decide, also in auto mode or under an
		// allow rule.
		reason := "a hook asks for approval"
		if hookReason != "" {
			reason += ": " + hookReason
		}
		verdict = permission.Verdict{Decision: permission.Ask, Reason: reason}
	}
	switch verdict.Decision {
	case permission.Deny:
		msg := "Not allowed: " + verdict.Reason
		a.emit(Event{Kind: EvToolEnd, CallID: call.ToolCallID, ToolName: call.ToolName, Input: input, Action: &action, Result: &tools.Result{Content: msg, IsError: true, Summary: "denied"}})
		return nil, nil, errorPart(call, msg)
	case permission.Ask:
		if a.opts.Approver == nil {
			msg := "This action needs the user's approval (" + verdict.Reason + "), but no one can approve it in this non-interactive run. " +
				"Explain what you wanted to do instead. (" + action.Summary + ")"
			if len(action.Outside) > 0 {
				msg = "Not run: it reaches outside the project (" + strings.Join(action.Outside, ", ") + "), which needs the user's " +
					"approval, and no one can approve it in this non-interactive run. Work with the project's files, the tools' results " +
					"and the documentation tools; if something can only be found elsewhere, say what you need."
			}
			a.emit(Event{Kind: EvToolEnd, CallID: call.ToolCallID, ToolName: call.ToolName, Input: input, Action: &action, Result: &tools.Result{Content: msg, IsError: true, Summary: "needs approval"}})
			return nil, nil, errorPart(call, msg)
		}
		resp, err := a.opts.Approver.Approve(ctx, ApprovalRequest{CallID: call.ToolCallID, Tool: call.ToolName, Input: input, Action: action, Reason: verdict.Reason})
		if err != nil || !resp.Allow {
			msg := "The user declined this action."
			if resp.Feedback != "" {
				msg += " Their instructions: " + resp.Feedback
			} else {
				msg += " Ask what they want instead, or choose another approach."
			}
			if ctx.Err() != nil {
				msg = "Interrupted by the user."
			}
			a.emit(Event{Kind: EvToolEnd, CallID: call.ToolCallID, ToolName: call.ToolName, Input: input, Action: &action, Result: &tools.Result{Content: msg, IsError: true, Summary: "declined"}})
			return nil, nil, errorPart(call, msg)
		}
		if resp.Always && action.RuleHint != "" && a.opts.Perms != nil {
			_ = a.opts.Perms.AllowForSession(action.RuleHint)
		}
		if resp.AcceptEdits && a.opts.Perms != nil {
			a.opts.Perms.SetMode(permission.ModeAcceptEdits)
		}
	}
	return tool, input, nil
}

func (a *Agent) execute(ctx context.Context, call llm.Part, tool tools.Tool, input json.RawMessage) llm.Part {
	env := a.opts.Env.WithCall(call.ToolCallID)
	action, _ := safeDescribe(tool, env, input)
	a.emit(Event{Kind: EvToolStart, CallID: call.ToolCallID, ToolName: call.ToolName, Input: input, Action: &action})
	start := time.Now()
	res := safeRun(ctx, tool, env, input)
	for _, path := range res.Changed {
		a.markChanged(path)
	}
	// Shell commands, sub-agents and MCP tools report no changes: find the
	// Terraform files they wrote, so the gate checks those too.
	if len(res.Changed) == 0 && writesUnreported(call.ToolName) {
		for _, path := range touchedTerraform(env.Root, start.Add(-2*time.Second)) {
			a.markChanged(path)
		}
	}
	content := res.Content
	if a.opts.Hooks != nil {
		hr := a.opts.Hooks.PostToolUse(ctx, call.ToolName, input, res)
		a.showHookMessages(hr)
		if hr.Halt {
			a.haltTurn(hr.Reason)
		}
		if hr.Decision == HookBlock || hr.Decision == HookDeny {
			content += "\n\n<post-tool-hook>\n" + hr.Reason + "\n</post-tool-hook>"
		}
		if hr.Context != "" {
			content += "\n\n<post-tool-hook>\n" + hr.Context + "\n</post-tool-hook>"
		}
	}
	a.emit(Event{Kind: EvToolEnd, CallID: call.ToolCallID, ToolName: call.ToolName, Input: input, Action: &action, Result: res})
	if len(res.Images) > 0 {
		a.mu.Lock()
		if a.toolImages == nil {
			a.toolImages = map[string][]llm.Part{}
		}
		a.toolImages[call.ToolCallID] = res.Images
		a.mu.Unlock()
	}
	if strings.TrimSpace(content) == "" {
		content = "(no output)"
	}
	return llm.Part{Kind: llm.PartToolResult, ToolCallID: call.ToolCallID, ToolName: call.ToolName, Text: content, IsError: res.IsError}
}

// safeDescribe turns a panic in a tool's Describe into an error: tools
// are described in parallel goroutines, where a panic ends the process.
func safeDescribe(tool tools.Tool, env *tools.Env, input json.RawMessage) (a tools.Action, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("internal error in %s: %v", tool.Name(), r)
		}
	}()
	return tool.Describe(env, input)
}

// safeCheck turns a panic in the quality gate into a failed check with the
// reason, instead of ending the session.
func safeCheck(ctx context.Context, g Gate, files []string, emit func(Event)) (report string, pass bool) {
	defer func() {
		if r := recover(); r != nil {
			report, pass = fmt.Sprintf("The quality gate failed with an internal error (%v); the changes are unchecked. Tell the user.", r), false
		}
	}()
	return g.Check(ctx, files, emit)
}

// safeRun turns tool panics into error results.
func safeRun(ctx context.Context, tool tools.Tool, env *tools.Env, input json.RawMessage) (res *tools.Result) {
	defer func() {
		if r := recover(); r != nil {
			res = tools.Errorf("internal error in %s: %v", tool.Name(), r)
		}
	}()
	res = tool.Run(ctx, env, input)
	if res == nil {
		res = &tools.Result{Content: "(no result)"}
	}
	return res
}

func (a *Agent) markChanged(path string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.changed[path] = true
}

func (a *Agent) changedFiles() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]string, 0, len(a.changed))
	for p := range a.changed {
		out = append(out, p)
	}
	return out
}

// haltTurn records that a hook ended the turn ({"continue": false}).
func (a *Agent) haltTurn(reason string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.halted = true
	if a.haltReason == "" {
		a.haltReason = reason
	}
}

func (a *Agent) takeHalt() (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	reason, halted := a.haltReason, a.halted
	a.halted, a.haltReason = false, ""
	return reason, halted
}

// touchesSecrets reports whether an action would show secrets or names a
// protected file: only the user can approve that.
func (a *Agent) touchesSecrets(action tools.Action) bool {
	if len(action.Sensitive) > 0 {
		return true
	}
	if a.opts.Perms != nil {
		for _, p := range action.Paths {
			if a.opts.Perms.IsProtected(p) {
				return true
			}
		}
	}
	return false
}

// gateFiles returns the changed files and those that failed the last
// gate check.
func (a *Agent) gateFiles() []string {
	files := a.changedFiles()
	for _, f := range a.gateFailed {
		if !slices.Contains(files, f) {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	return files
}

// writesUnreported reports whether a tool can change files without
// listing them in its result.
func writesUnreported(tool string) bool {
	return tool == "bash" || tool == "task" || strings.HasPrefix(tool, "mcp__")
}

// touchedTerraform returns the Terraform files below root modified since
// a time. It skips hidden directories, .terraform among them, and stops
// after 50,000 entries.
func touchedTerraform(root string, since time.Time) []string {
	if root == "" {
		return nil
	}
	var out []string
	seen := 0
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if seen++; seen > 50000 {
			return filepath.SkipAll
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".tf") && !strings.HasSuffix(name, ".tf.json") && !strings.HasSuffix(name, ".tftest.hcl") {
			return nil
		}
		if info, err := d.Info(); err == nil && !info.ModTime().Before(since) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func (a *Agent) clearChanged() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.changed = map[string]bool{}
}

func (a *Agent) showHookMessages(hr HookResult) {
	for _, m := range hr.Messages {
		a.emit(Event{Kind: EvNotice, Level: LevelInfo, Text: m})
	}
}

// sanitize repairs a history so every tool call has a result, which
// providers require (e.g. after a crash mid-turn).
func sanitize(h []llm.Message) []llm.Message {
	var out []llm.Message
	for i, m := range h {
		out = append(out, m)
		if m.Role != llm.RoleAssistant {
			continue
		}
		calls := m.ToolCalls()
		if len(calls) == 0 {
			continue
		}
		answered := map[string]bool{}
		if i+1 < len(h) && h[i+1].Role == llm.RoleUser {
			for _, p := range h[i+1].Parts {
				if p.Kind == llm.PartToolResult {
					answered[p.ToolCallID] = true
				}
			}
		}
		var missing []llm.Part
		for _, c := range calls {
			if !answered[c.ToolCallID] {
				missing = append(missing, llm.Part{Kind: llm.PartToolResult, ToolCallID: c.ToolCallID, ToolName: c.ToolName, Text: "This tool call did not complete (the session was interrupted).", IsError: true})
			}
		}
		if len(missing) == 0 {
			continue
		}
		if i+1 < len(h) && h[i+1].Role == llm.RoleUser {
			// Prepend the missing results to the next user message.
			h[i+1].Parts = append(missing, h[i+1].Parts...)
		} else {
			out = append(out, llm.Message{Role: llm.RoleUser, Parts: missing})
		}
	}
	return out
}

// plural writes a count with its noun: 1 round, 2 rounds.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// takeToolImages returns the images of these tool results, each after a
// line naming the call it came from.
func (a *Agent) takeToolImages(results []llm.Part) []llm.Part {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []llm.Part
	for _, r := range results {
		imgs := a.toolImages[r.ToolCallID]
		if len(imgs) == 0 {
			continue
		}
		delete(a.toolImages, r.ToolCallID)
		out = append(out, llm.Part{Kind: llm.PartText, Text: fmt.Sprintf("The image from the %s call %s:", r.ToolName, r.ToolCallID)})
		out = append(out, imgs...)
	}
	return out
}

// GateRelayMark starts the lines of a gate report that the user must hear
// even when the gate passes.
const GateRelayMark = "tell the user: "

// relayNotes are the lines of a gate report marked for the user.
func relayNotes(report string) []string {
	var out []string
	for _, line := range strings.Split(report, "\n") {
		if text, ok := strings.CutPrefix(strings.TrimSpace(line), GateRelayMark); ok {
			out = append(out, "- "+text)
		}
	}
	return out
}
