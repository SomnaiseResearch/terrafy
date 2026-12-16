package gui

import (
	"encoding/json"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// transcript turns a conversation's history into the events the window
// draws, so a conversation that is opened again shows what happened.
// Messages the agent adds itself (gate reports, stop hooks, "Continue.")
// become notes, not turns of the user.
func transcript(history []llm.Message) []map[string]any {
	var out []map[string]any
	open := false
	end := func() {
		if open {
			out = append(out, map[string]any{"kind": "turnEnd"})
			open = false
		}
	}
	names := map[string]string{}
	for _, m := range history {
		switch m.Role {
		case llm.RoleUser:
			for _, p := range m.Parts {
				switch p.Kind {
				case llm.PartToolResult:
					content := p.Text
					if len(content) > maxContent {
						content = content[:maxContent] + "\n… (cut for the interface)"
					}
					out = append(out, map[string]any{"kind": "toolEnd", "callId": p.ToolCallID, "tool": names[p.ToolCallID],
						"result": map[string]any{"content": content, "summary": firstLine(content, 80), "isError": p.IsError}})
				case llm.PartText:
					text := strings.TrimSpace(stripReminders(p.Text))
					switch {
					case text == "" || text == "Continue.":
					case strings.HasPrefix(text, "<quality-gate>"):
						out = append(out, map[string]any{"kind": "notice", "text": "The quality gate sent findings back; the agent worked on them."})
					case strings.HasPrefix(text, "<stop-hook>"):
						out = append(out, map[string]any{"kind": "notice", "text": "A stop hook asked to continue."})
					case strings.HasPrefix(text, "This session continues from an earlier conversation"):
						out = append(out, map[string]any{"kind": "notice", "text": "The earlier part of this conversation was summarized to save context."})
					default:
						end()
						out = append(out, map[string]any{"kind": "user", "text": text})
						open = true
					}
				}
			}
		case llm.RoleAssistant:
			for _, p := range m.Parts {
				switch p.Kind {
				case llm.PartText:
					if strings.TrimSpace(p.Text) != "" {
						out = append(out, map[string]any{"kind": "text", "text": p.Text}, map[string]any{"kind": "assistantDone"})
					}
				case llm.PartToolCall:
					names[p.ToolCallID] = p.ToolName
					ev := map[string]any{"kind": "toolStart", "callId": p.ToolCallID, "tool": p.ToolName}
					if json.Valid(p.ToolInput) {
						ev["input"] = json.RawMessage(p.ToolInput)
					}
					out = append(out, ev)
				}
			}
		}
	}
	end()
	return out
}

// stripReminders removes the system reminders Terrafy puts before a prompt.
func stripReminders(s string) string {
	for strings.HasPrefix(strings.TrimSpace(s), "<system-reminder>") {
		i := strings.Index(s, "</system-reminder>")
		if i < 0 {
			return s
		}
		s = s[i+len("</system-reminder>"):]
	}
	return s
}

func firstLine(s string, n int) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(s), "\n", 2)[0])
	if len(line) > n {
		line = line[:n] + "..."
	}
	return line
}
