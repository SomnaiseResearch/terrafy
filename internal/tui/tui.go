// Package tui is the interactive terminal interface. It runs inline (no
// alternate screen): finished output goes into the terminal's scrollback,
// only the live part (streaming text, running tools, dialogs, input and
// status line) is redrawn.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

type agentMsg struct{ ev agent.Event }

type runDoneMsg struct{ err error }

type approvalMsg struct {
	req   agent.ApprovalRequest
	reply chan agent.ApprovalResponse
}

type questionMsg struct {
	q     tools.Question
	reply chan string
}

// forwarder buffers events until the program exists.
type forwarder struct {
	mu      sync.Mutex
	p       *tea.Program
	pending []agent.Event
}

func (f *forwarder) emit(e agent.Event) {
	f.mu.Lock()
	p := f.p
	if p == nil {
		f.pending = append(f.pending, e)
		f.mu.Unlock()
		return
	}
	f.mu.Unlock()
	p.Send(agentMsg{e})
}

func (f *forwarder) set(p *tea.Program) {
	f.mu.Lock()
	f.p = p
	pending := f.pending
	f.pending = nil
	f.mu.Unlock()
	go func() {
		for _, e := range pending {
			p.Send(agentMsg{e})
		}
	}()
}

// prompts lets one dialog at a time ask the user: parallel sub-agents
// asked at once, and the second dialog replaced the first, whose agent
// then waited forever.
var prompts = make(chan struct{}, 1)

// acquirePrompt waits until no other dialog is open.
func acquirePrompt(ctx context.Context) error {
	select {
	case prompts <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func releasePrompt() { <-prompts }

type approver struct{ p *tea.Program }

// Approve implements agent.Approver by asking in the interface.
func (a *approver) Approve(ctx context.Context, req agent.ApprovalRequest) (agent.ApprovalResponse, error) {
	if err := acquirePrompt(ctx); err != nil {
		return agent.ApprovalResponse{}, err
	}
	defer releasePrompt()
	reply := make(chan agent.ApprovalResponse, 1)
	a.p.Send(approvalMsg{req: req, reply: reply})
	select {
	case r := <-reply:
		return r, nil
	case <-ctx.Done():
		return agent.ApprovalResponse{}, ctx.Err()
	}
}

func asker(p *tea.Program) func(ctx context.Context, q tools.Question) (string, error) {
	return func(ctx context.Context, q tools.Question) (string, error) {
		if err := acquirePrompt(ctx); err != nil {
			return "", err
		}
		defer releasePrompt()
		reply := make(chan string, 1)
		p.Send(questionMsg{q: q, reply: reply})
		select {
		case a := <-reply:
			if a == "" {
				return "", errors.New("the user dismissed the question")
			}
			return a, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

// Run starts the interface and returns when the user quits.
func Run(ctx context.Context, opts app.Options, initial string) error {
	// The theme asks the terminal for its background color. That has to
	// happen before any Bubble Tea program reads the keyboard: otherwise
	// the program takes the answer, the question waits, and nothing shows
	// until a key is pressed (seen in Warp), and the waiting read later
	// swallows typed or pasted input.
	ui.Current()
	opts, err := startup(ctx, opts)
	if errors.Is(err, errLeave) {
		return nil
	}
	if err != nil {
		return err
	}
	fwd := &forwarder{}
	opts.Interactive = true
	a, err := app.New(ctx, opts, fwd.emit)
	if err != nil {
		return err
	}
	defer a.Close()
	m := newModel(ctx, a, initial)
	p := tea.NewProgram(m, tea.WithContext(ctx))
	fwd.set(p)
	a.Agent.SetApprover(&approver{p: p})
	if env := a.Agent.Env(); env != nil {
		env.Ask = asker(p)
	}
	final, err := p.Run()
	// The full screen is gone; what stays in the terminal is a summary of
	// the session.
	if fm, ok := final.(model); ok {
		fmt.Fprintln(os.Stdout, fm.sessionSummary())
	}
	if errors.Is(err, tea.ErrProgramKilled) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
