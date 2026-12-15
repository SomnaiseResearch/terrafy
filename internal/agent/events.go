// Package agent runs the conversation loop: it streams model responses,
// checks and executes tool calls, enforces the quality gate and keeps the
// context within the model's window.
package agent

import (
	"context"
	"encoding/json"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// EventKind identifies an agent event.
type EventKind int

const (
	EvTurnStart EventKind = iota
	EvTextDelta
	EvThinkingDelta
	EvAssistantDone // the assistant message of one model response is complete
	EvToolPending   // the model started a tool call (input still streaming)
	EvToolStart     // the tool call was approved and starts running
	EvToolProgress
	EvToolEnd
	EvUsage
	EvRetry
	EvNotice
	EvCompaction
	EvGoal // a goal check finished (see GoalAchieved)
	EvGate // a quality gate stage changed (see GateStage, GateStatus)
	EvTurnEnd
	EvError
	// EvStreamReset discards the text and thinking streamed for the current
	// response: the connection dropped and the request is sent again.
	EvStreamReset
)

// Level is the severity of a notice.
type Level int

const (
	LevelInfo Level = iota
	LevelWarn
	LevelError
)

// Event is sent to the UI.
type Event struct {
	Kind     EventKind
	Text     string
	Level    Level
	CallID   string
	ToolName string
	Input    json.RawMessage
	Action   *tools.Action
	Result   *tools.Result
	Message  *llm.Message
	// Usage of the last response; Total is the session total.
	Usage         llm.Usage
	Total         llm.Usage
	Cost          float64
	ContextTokens int
	ContextWindow int
	StopReason    llm.StopReason
	Err           error
	// Quality gate stages: GateStage is schema, validate, scan, suppressions
	// or done; GateStatus is running, pass, fail or skip.
	GateStage  string
	GateStatus string
	// Goal checks.
	GoalAchieved bool
	GoalNext     string
	GoalRound    int
	GoalMax      int
}

// ApprovalRequest asks the user to approve an action.
type ApprovalRequest struct {
	CallID string
	Tool   string
	Input  json.RawMessage
	Action tools.Action
	Reason string
}

// ApprovalResponse is the user's answer.
type ApprovalResponse struct {
	Allow bool
	// Always adds the action's rule hint as a session allow rule.
	Always bool
	// AcceptEdits switches the session to accept-edits mode.
	AcceptEdits bool
	// Feedback is sent to the model when the user declines.
	Feedback string
}

// Approver asks the user. Headless runs use a policy instead.
type Approver interface {
	Approve(ctx context.Context, req ApprovalRequest) (ApprovalResponse, error)
}

// HookDecision is the effect of a hook.
type HookDecision int

const (
	HookNone HookDecision = iota
	HookAllow
	HookDeny
	HookAsk
	HookBlock // stop hooks: keep working; prompt hooks: drop the prompt
)

// HookResult is what hooks report back.
type HookResult struct {
	Decision HookDecision
	Reason   string
	// Context is added to the conversation (prompt and session hooks) or to
	// the tool result (post tool hooks).
	Context      string
	UpdatedInput json.RawMessage
	// Messages are shown to the user.
	Messages []string
	// Halt ends the turn ({"continue": false}); Reason says why.
	Halt bool
}

// hookRank orders decisions: a refusal wins over a question, a question
// over an approval.
func hookRank(d HookDecision) int {
	switch d {
	case HookDeny, HookBlock:
		return 3
	case HookAsk:
		return 2
	case HookAllow:
		return 1
	}
	return 0
}

// Stronger reports whether d outranks the current decision.
func (d HookDecision) Stronger(than HookDecision) bool { return hookRank(d) > hookRank(than) }

// Hooks are user-configured commands around agent events.
type Hooks interface {
	SessionStart(ctx context.Context, source string) HookResult
	UserPromptSubmit(ctx context.Context, prompt string) HookResult
	PreToolUse(ctx context.Context, tool string, input json.RawMessage) HookResult
	PostToolUse(ctx context.Context, tool string, input json.RawMessage, result *tools.Result) HookResult
	Stop(ctx context.Context, stopHookActive bool) HookResult
}

// Gate checks the agent's changes before it may finish a turn.
type Gate interface {
	// Check inspects the changed files and returns a report for the model
	// and whether the changes pass.
	Check(ctx context.Context, changed []string, emit func(Event)) (report string, pass bool)
}

// Recorder persists the conversation.
type Recorder interface {
	RecordMessage(m llm.Message) error
	RecordUsage(model string, u llm.Usage, cost float64) error
	RecordCompaction(summary string) error
}
