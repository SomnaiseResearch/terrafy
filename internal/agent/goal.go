package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// Goal is a condition the agent keeps working toward across turns. After
// each turn an independent check reads the conversation and decides
// whether the goal holds; if not, the agent continues with the reason.
type Goal struct {
	Text      string
	MaxRounds int
	Rounds    int
	Started   time.Time
	// LastReason is the explanation of the latest check.
	LastReason string
}

// GoalVerdict is the result of one goal check.
type GoalVerdict struct {
	Achieved bool   `json:"achieved"`
	Reason   string `json:"reason"`
	Next     string `json:"next"`
}

const defaultGoalRounds = 8

// SetGoal starts pursuing a goal. maxRounds bounds how often the agent is
// sent back to work (0 uses the default).
func (a *Agent) SetGoal(text string, maxRounds int) {
	if maxRounds <= 0 {
		maxRounds = defaultGoalRounds
	}
	a.mu.Lock()
	a.goal = &Goal{Text: strings.TrimSpace(text), MaxRounds: maxRounds, Started: time.Now()}
	a.mu.Unlock()
}

// ClearGoal stops pursuing the goal.
func (a *Agent) ClearGoal() {
	a.mu.Lock()
	a.goal = nil
	a.mu.Unlock()
}

// CurrentGoal returns a copy of the active goal, or nil.
func (a *Agent) CurrentGoal() *Goal {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.goal == nil {
		return nil
	}
	g := *a.goal
	return &g
}

const goalCheckPrompt = `<goal-check>
You are now an independent and strict reviewer, not the agent. Decide whether this goal is fully achieved:

<goal>
%s
</goal>

Judge only by evidence in the conversation: files that were written, tool results, validation, plan, test and
scan output. A claim by the assistant without such evidence does not count. Every part of the goal must be done;
work that failed, was skipped or could not be verified means the goal is not achieved, unless it is impossible
in this environment (for example no credentials for a real apply) and the assistant said so.

Do not call any tools. Answer with one JSON object and nothing else:
{"achieved": true or false, "reason": "one or two sentences", "next": "the most important remaining step, empty if achieved"}
</goal-check>`

var jsonObject = regexp.MustCompile(`(?s)\{.*\}`)

// checkGoal asks the model for an independent verdict. The request reuses
// the cached prefix (system prompt, tools and history) and is not added
// to the history.
func (a *Agent) checkGoal(ctx context.Context, g *Goal) (GoalVerdict, error) {
	a.mu.Lock()
	opts := a.opts
	msgs := append([]llm.Message(nil), a.history...)
	a.mu.Unlock()
	prompt := fmt.Sprintf(goalCheckPrompt, g.Text)
	if opts.GoalProvider != nil {
		return a.checkGoalWith(ctx, opts, msgs, prompt)
	}
	// The check is a user message; merge it into a trailing user message
	// so roles keep alternating.
	if n := len(msgs); n > 0 && msgs[n-1].Role == llm.RoleUser {
		last := msgs[n-1]
		last.Parts = append(append([]llm.Part(nil), last.Parts...), llm.Part{Kind: llm.PartText, Text: prompt})
		msgs[n-1] = last
	} else {
		msgs = append(msgs, llm.UserText(prompt))
	}
	req := &llm.Request{
		Model:        opts.Model.ID,
		System:       opts.System,
		Messages:     msgs,
		Tools:        opts.Tools.Specs(opts.ToolFilter),
		MaxTokens:    4000,
		Effort:       opts.Effort,
		ShowThinking: opts.ShowThinking,
		SessionID:    opts.SessionID,
	}
	resp, err := opts.Provider.Stream(ctx, req, func(llm.Event) {})
	if err != nil {
		return GoalVerdict{}, err
	}
	cost := llm.Cost(opts.Model, resp.Usage)
	a.mu.Lock()
	a.total.Add(resp.Usage)
	a.cost += cost
	a.mu.Unlock()
	return parseVerdict(resp.Message.Text()), nil
}

// checkGoalWith asks the configured goal model. It gets the session as a
// plain transcript, so any provider can read it, and no tools.
func (a *Agent) checkGoalWith(ctx context.Context, opts Options, msgs []llm.Message, prompt string) (GoalVerdict, error) {
	text := transcript(msgs)
	const max = 400_000 // characters; keep the end, where the evidence is
	if len(text) > max {
		text = "[earlier conversation omitted]\n" + text[len(text)-max:]
	}
	req := &llm.Request{
		Model:     opts.GoalModel.ID,
		Messages:  []llm.Message{llm.UserText("<transcript>\n" + text + "\n</transcript>\n\n" + prompt)},
		MaxTokens: 4000,
		SessionID: opts.SessionID,
	}
	resp, err := opts.GoalProvider.Stream(ctx, req, func(llm.Event) {})
	if err != nil {
		return GoalVerdict{}, err
	}
	cost := llm.Cost(opts.GoalModel, resp.Usage)
	a.mu.Lock()
	a.total.Add(resp.Usage)
	a.cost += cost
	a.mu.Unlock()
	return parseVerdict(resp.Message.Text()), nil
}

// parseVerdict reads the JSON verdict. Anything unreadable counts as not
// achieved, so a confused check never ends the work early.
func parseVerdict(text string) GoalVerdict {
	m := jsonObject.FindString(text)
	var v GoalVerdict
	if m == "" || json.Unmarshal([]byte(m), &v) != nil {
		return GoalVerdict{Achieved: false, Reason: "the goal check gave no readable verdict", Next: "verify each part of the goal with tools and report the evidence"}
	}
	v.Reason = strings.TrimSpace(v.Reason)
	v.Next = strings.TrimSpace(v.Next)
	return v
}

// pursueGoal runs after a turn: it checks the goal and, while it does not
// hold and rounds remain, sends the agent back to work.
func (a *Agent) pursueGoal(ctx context.Context) error {
	for {
		g := a.CurrentGoal()
		if g == nil || ctx.Err() != nil {
			return nil
		}
		a.emit(Event{Kind: EvNotice, Level: LevelInfo, Text: "Checking the goal"})
		v, err := a.checkGoal(ctx, g)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: "The goal check failed: " + err.Error()})
			return nil
		}
		a.mu.Lock()
		if a.goal != nil {
			a.goal.LastReason = v.Reason
		}
		a.mu.Unlock()
		if v.Achieved {
			a.emit(Event{Kind: EvGoal, Text: v.Reason, GoalAchieved: true, GoalRound: g.Rounds, GoalMax: g.MaxRounds})
			a.ClearGoal()
			return nil
		}
		a.emit(Event{Kind: EvGoal, Text: v.Reason, GoalNext: v.Next, GoalRound: g.Rounds, GoalMax: g.MaxRounds})
		if g.Rounds >= g.MaxRounds {
			a.emit(Event{Kind: EvNotice, Level: LevelWarn, Text: fmt.Sprintf("The goal is not achieved after %d rounds; stopping. Run /goal again to continue.", g.Rounds)})
			a.ClearGoal()
			return nil
		}
		a.mu.Lock()
		if a.goal != nil {
			a.goal.Rounds++
		}
		a.gateRound = 0
		a.mu.Unlock()
		msg := "<goal-status>\nThe goal is not achieved yet.\nGoal: " + g.Text + "\nReviewer: " + v.Reason
		if v.Next != "" {
			msg += "\nNext step: " + v.Next
		}
		msg += "\nKeep working until the goal is achieved, and verify it with tools.\n</goal-status>"
		a.append(llm.UserText(msg))
		if err := a.loop(ctx); err != nil {
			return err
		}
	}
}
