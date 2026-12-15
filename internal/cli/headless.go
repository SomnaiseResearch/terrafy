package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/attach"
	"github.com/SomnaiseResearch/terrafy/internal/commands"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

type headless struct {
	format   string
	out, err io.Writer
	mu       sync.Mutex
	lastText strings.Builder
	final    string
	errText  string
	stop     llm.StopReason
	midLine  bool
	// ended is the last turn's stop reason and text; goalMet is set when
	// the goal check confirmed the goal.
	ended     llm.StopReason
	endedText string
	goalMet   bool
}

// unfinished says why a run that raised no error still did not finish its
// task: a goal the check did not confirm, a turn cut short (max_turns,
// interrupt, a hook), or a refusal. Empty when the run finished.
func (h *headless) unfinished(goal string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case goal != "" && !h.goalMet:
		return "the goal was not achieved"
	case h.ended == llm.StopRefusal:
		return "the model refused"
	case h.ended == llm.StopOther && h.endedText != "":
		return "the turn ended early: " + h.endedText
	case h.ended == llm.StopOther:
		return "the turn ended early"
	}
	return ""
}

func (h *headless) emit(e agent.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case e.Kind == agent.EvTurnEnd:
		h.ended, h.endedText = e.StopReason, e.Text
	case e.Kind == agent.EvGoal && e.GoalAchieved:
		h.goalMet = true
	}
	if h.format == "stream-json" {
		h.streamJSON(e)
		return
	}
	t := ui.Current()
	switch e.Kind {
	case agent.EvTurnStart, agent.EvStreamReset:
		h.lastText.Reset()
		if e.Kind == agent.EvStreamReset && h.format == "text" && h.midLine {
			fmt.Fprintln(h.out)
			h.midLine = false
		}
	case agent.EvTextDelta:
		h.lastText.WriteString(e.Text)
		if h.format == "text" {
			fmt.Fprint(h.out, e.Text)
			h.midLine = !strings.HasSuffix(e.Text, "\n")
		}
	case agent.EvAssistantDone:
		if e.Message != nil {
			if txt := e.Message.Text(); strings.TrimSpace(txt) != "" {
				h.final = txt
			}
		}
		h.stop = e.StopReason
		if h.format == "text" && h.midLine {
			fmt.Fprintln(h.out)
			h.midLine = false
		}
	case agent.EvToolStart:
		if h.format == "text" {
			label := e.ToolName
			if e.Action != nil && e.Action.Summary != "" {
				label = e.Action.Summary
			}
			lipgloss.Fprintln(h.err, t.Fg(t.Primary).Render("  ▸ ")+t.Fg(t.Muted).Render(e.ToolName+"  ")+label)
		}
	case agent.EvToolEnd:
		if h.format == "text" && e.Result != nil {
			mark, color := "✓", t.Success
			if e.Result.IsError {
				mark, color = "✗", t.Error
			}
			lipgloss.Fprintln(h.err, "    "+t.Fg(color).Render(mark)+" "+t.Faint.Render(oneLine(e.Result.Summary)))
		}
	case agent.EvNotice, agent.EvRetry, agent.EvCompaction:
		if h.format == "text" {
			lipgloss.Fprintln(h.err, t.Fg(t.Accent).Render("  ! ")+e.Text)
		}
	case agent.EvGate:
		if h.format == "text" && e.GateStatus != "running" {
			mark := map[string]string{"pass": "✓", "fail": "✗", "skip": "–", "note": "•"}[e.GateStatus]
			detail := ""
			if e.Text != "" {
				detail = "  " + e.Text
			}
			if e.GateStage == "done" {
				lipgloss.Fprintln(h.err, t.Fg(t.Primary).Render("  ◈ quality gate ")+mark+t.Faint.Render(detail))
			} else {
				lipgloss.Fprintln(h.err, t.Faint.Render("    "+mark+" "+e.GateStage+detail))
			}
		}
	case agent.EvGoal:
		if h.format == "text" {
			if e.GoalAchieved {
				lipgloss.Fprintln(h.err, t.Fg(t.Success).Render("  ◎ goal achieved: ")+e.Text)
			} else {
				head := fmt.Sprintf("  ◎ goal not yet (round %d of %d): ", e.GoalRound+1, e.GoalMax)
				if e.GoalRound >= e.GoalMax {
					head = fmt.Sprintf("  ◎ goal not achieved after %d %s: ", e.GoalMax, plural(e.GoalMax, "round", "rounds"))
				}
				lipgloss.Fprintln(h.err, t.Fg(t.Warning).Render(head)+e.Text)
			}
		}
	case agent.EvError:
		h.errText = e.Text
		if h.format == "text" {
			lipgloss.Fprintln(h.err, t.Fg(t.Error).Render("  error: ")+e.Text)
		}
	}
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 160 {
		s = s[:157] + "..."
	}
	return s
}

func (h *headless) streamJSON(e agent.Event) {
	m := map[string]any{}
	switch e.Kind {
	case agent.EvStreamReset:
		m["type"] = "stream_reset"
	case agent.EvTextDelta:
		m["type"], m["text"] = "text_delta", e.Text
	case agent.EvThinkingDelta:
		m["type"], m["text"] = "thinking_delta", e.Text
	case agent.EvAssistantDone:
		m["type"], m["message"], m["stop_reason"] = "assistant", e.Message, e.StopReason
	case agent.EvToolStart:
		m["type"], m["id"], m["tool"], m["input"] = "tool_start", e.CallID, e.ToolName, e.Input
		if e.Action != nil {
			m["summary"], m["risk"] = e.Action.Summary, e.Action.Risk.String()
		}
	case agent.EvToolEnd:
		m["type"], m["id"], m["tool"] = "tool_end", e.CallID, e.ToolName
		if e.Result != nil {
			m["is_error"], m["summary"], m["content"] = e.Result.IsError, e.Result.Summary, e.Result.Content
		}
	case agent.EvUsage:
		m["type"], m["usage"], m["total"], m["cost_usd"], m["context_tokens"] = "usage", e.Usage, e.Total, e.Cost, e.ContextTokens
	case agent.EvNotice, agent.EvRetry, agent.EvCompaction:
		m["type"], m["text"] = "notice", e.Text
	case agent.EvGate:
		m["type"], m["stage"], m["status"], m["detail"] = "gate", e.GateStage, e.GateStatus, e.Text
	case agent.EvGoal:
		m["type"], m["achieved"], m["reason"], m["next"], m["round"] = "goal", e.GoalAchieved, e.Text, e.GoalNext, e.GoalRound
	case agent.EvError:
		m["type"], m["error"] = "error", e.Text
	case agent.EvTurnEnd:
		m["type"], m["stop_reason"] = "turn_end", e.StopReason
	default:
		return
	}
	data, _ := json.Marshal(m)
	fmt.Fprintln(h.out, string(data))
}

func runHeadless(ctx context.Context, f *rootFlags, prompt string) error {
	if f.theme != "" {
		ui.SetTheme(f.theme)
	}
	switch f.outputFormat {
	case "text", "json", "stream-json":
	default:
		return fmt.Errorf("unknown output format %q", f.outputFormat)
	}
	h := &headless{format: f.outputFormat, out: os.Stdout, err: os.Stderr}
	a, err := app.New(ctx, appOptions(f, false), h.emit)
	if err != nil {
		return err
	}
	defer a.Close()
	for _, r := range f.allow {
		if err := a.Perms.AllowForSession(r); err != nil {
			return err
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	go func() {
		select {
		case <-sig:
			cancel()
		case <-runCtx.Done():
		}
	}()

	if strings.HasPrefix(prompt, "/") {
		fields := strings.Fields(strings.TrimPrefix(prompt, "/"))
		if len(fields) > 0 {
			if c, ok := commands.Find(a.Commands, fields[0]); ok {
				prompt = c.Expand(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(prompt, "/"), fields[0])))
			}
		}
	}
	if f.goal != "" {
		a.Agent.SetGoal(f.goal, f.goalRounds)
	}
	// @path mentions attach files and images, as in the interface.
	expanded, _, images := attach.Mentions(prompt, a.WorkDir, a.Perms.IsProtected)
	runErr := a.Agent.Run(runCtx, expanded, images...)
	total, cost, _ := a.Agent.Usage()
	unfinished := ""
	if runErr == nil {
		unfinished = h.unfinished(f.goal)
	}
	switch f.outputFormat {
	case "json":
		res := map[string]any{
			"result":      h.final,
			"session_id":  a.Session.ID,
			"model":       a.ModelKey,
			"stop_reason": h.stop,
			"usage":       total,
			"is_error":    runErr != nil || h.errText != "",
		}
		if a.Model.PriceKnown {
			res["cost_usd"] = cost
		}
		if h.errText != "" {
			res["error"] = h.errText
		}
		if unfinished != "" {
			res["unfinished"] = unfinished
		}
		data, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(data))
	case "text":
		t := ui.Current()
		in := total.InputTokens + total.CacheReadTokens + total.CacheWriteTokens
		costText := ""
		if a.Model.PriceKnown {
			costText = fmt.Sprintf("  ·  $%.4f", cost)
		}
		// The blank line apart: rendered together, it would be padded
		// with spaces to the width of the summary.
		fmt.Fprintln(os.Stderr)
		lipgloss.Fprintln(os.Stderr, t.Faint.Render(fmt.Sprintf("%s  ·  in %d (cached %d)  ·  out %d%s  ·  session %s",
			a.ModelKey, in, total.CacheReadTokens, total.OutputTokens, costText, a.Session.ID)))
	}
	if runErr != nil || h.errText != "" {
		return exitError{code: 1}
	}
	if unfinished != "" {
		// Exit code 2: no error, but the task is not done; CI must not
		// read it as success.
		if f.outputFormat == "text" {
			lipgloss.Fprintln(os.Stderr, ui.Current().Fg(ui.Current().Warning).Render("  not finished: ")+unfinished)
		}
		return exitError{code: 2}
	}
	return nil
}
