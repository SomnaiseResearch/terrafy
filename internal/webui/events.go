package webui

import (
	"encoding/json"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
)

var kindNames = map[agent.EventKind]string{
	agent.EvTurnStart:      "turnStart",
	agent.EvTextDelta:      "text",
	agent.EvThinkingDelta:  "thinking",
	agent.EvAssistantDone:  "assistantDone",
	agent.EvToolPending:    "toolPending",
	agent.EvToolStart:      "toolStart",
	agent.EvToolProgress:   "toolProgress",
	agent.EvToolEnd:        "toolEnd",
	agent.EvUsage:          "usage",
	agent.EvRetry:          "retry",
	agent.EvNotice:         "notice",
	agent.EvCompaction:     "compaction",
	agent.EvGoal:           "goal",
	agent.EvGate:           "gate",
	agent.EvTurnEnd:        "turnEnd",
	agent.EvError:          "error",
	agent.EvStreamReset:    "streamReset",
}

var levelNames = map[agent.Level]string{agent.LevelInfo: "info", agent.LevelWarn: "warn", agent.LevelError: "error"}

// maxContent bounds a tool result sent to the browser; the model got all
// of it.
const maxContent = 60000

// convert turns an agent event into what the browser reads.
func convert(ev agent.Event) map[string]any {
	out := map[string]any{"kind": kindNames[ev.Kind]}
	if ev.Text != "" {
		out["text"] = ev.Text
	}
	if ev.Kind == agent.EvNotice || ev.Kind == agent.EvError {
		out["level"] = levelNames[ev.Level]
	}
	if ev.CallID != "" {
		out["callId"] = ev.CallID
	}
	if ev.ToolName != "" {
		out["tool"] = ev.ToolName
	}
	if len(ev.Input) > 0 && json.Valid(ev.Input) {
		out["input"] = json.RawMessage(ev.Input)
	}
	if ev.Action != nil {
		out["action"] = map[string]any{"summary": ev.Action.Summary, "risk": ev.Action.Risk.String(), "reasons": ev.Action.Reasons, "preview": ev.Action.Preview}
	}
	if r := ev.Result; r != nil {
		content := r.Content
		if len(content) > maxContent {
			content = content[:maxContent] + "\n… (cut for the interface)"
		}
		res := map[string]any{"content": content, "summary": r.Summary, "isError": r.IsError, "changed": r.Changed}
		if r.Display != nil {
			if data, err := json.Marshal(r.Display); err == nil && len(data) < 2_000_000 {
				res["display"] = json.RawMessage(data)
			}
		}
		out["result"] = res
	}
	switch ev.Kind {
	case agent.EvUsage, agent.EvTurnEnd:
		out["total"] = ev.Total
		out["cost"] = ev.Cost
		out["contextTokens"] = ev.ContextTokens
		out["contextWindow"] = ev.ContextWindow
		if ev.StopReason != "" {
			out["stopReason"] = ev.StopReason
		}
	case agent.EvGate:
		out["stage"] = ev.GateStage
		out["status"] = ev.GateStatus
	case agent.EvGoal:
		out["achieved"] = ev.GoalAchieved
		out["next"] = ev.GoalNext
		out["round"] = ev.GoalRound
		out["max"] = ev.GoalMax
	}
	if ev.Err != nil {
		out["error"] = ev.Err.Error()
	}
	return out
}
