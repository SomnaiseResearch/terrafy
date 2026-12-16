// Package gui is the session behind Terrafy's graphical interface, the
// desktop app: the conversation with streaming text, tool calls with
// their results (plans, diffs, gate stages), approvals and questions, the
// model and the session's cost. The window calls the session directly
// (Call) and receives its events through a callback; nothing listens on
// the network. The terminal interface and the CLI stay as they are and
// share the agent, its tools and the configuration.
package gui

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/llm/providers"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

//go:embed static
var static embed.FS

// Assets are the interface's files: HTML, CSS, JavaScript and the mark.
func Assets() fs.FS {
	sub, err := fs.Sub(static, "static")
	if err != nil {
		panic(err)
	}
	return sub
}

// Session connects one agent session to the window.
type Session struct {
	app  *app.App
	emit func([]byte)
	mux  *http.ServeMux

	mu      sync.Mutex
	history [][]byte // events so far, replayed when the window reloads
	cancel  context.CancelFunc
	pending map[string]chan agent.ApprovalResponse
	answers map[string]chan string
	nextID  int
}

// Start opens a session for a project: the agent's events, approvals and
// questions go to emit as JSON.
func Start(ctx context.Context, opts app.Options, emit func([]byte)) (*Session, error) {
	fwd := &forwarder{}
	opts.Interactive = true
	a, err := app.New(ctx, opts, fwd.emit)
	if err != nil {
		return nil, err
	}
	s := newSession(a, emit)
	// A conversation opened again shows what happened before.
	for _, ev := range transcript(a.Agent.History()) {
		if data, err := json.Marshal(ev); err == nil {
			s.history = append(s.history, data)
		}
	}
	fwd.set(s.Emit)
	return s, nil
}

// ID is the conversation's session id; Title its first prompt.
func (s *Session) ID() string { return s.app.Session.ID }

// Title is the first prompt of the conversation, shortened.
func (s *Session) Title() string {
	for _, m := range s.app.Agent.History() {
		if m.Role != llm.RoleUser {
			continue
		}
		for _, p := range m.Parts {
			if p.Kind == llm.PartText {
				if t := strings.TrimSpace(stripReminders(p.Text)); t != "" && !strings.HasPrefix(t, "<") && t != "Continue." {
					return firstLine(t, 120)
				}
			}
		}
	}
	return ""
}

func newSession(a *app.App, emit func([]byte)) *Session {
	s := &Session{app: a, emit: emit, pending: map[string]chan agent.ApprovalResponse{}, answers: map[string]chan string{}}
	if a != nil && a.Agent != nil {
		a.Agent.SetApprover(s)
		if env := a.Agent.Env(); env != nil {
			env.Ask = s.ask
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/info", s.info)
	mux.HandleFunc("POST /api/prompt", s.prompt)
	mux.HandleFunc("POST /api/cancel", s.cancelTurn)
	mux.HandleFunc("POST /api/approve", s.approve)
	mux.HandleFunc("POST /api/answer", s.answer)
	mux.HandleFunc("POST /api/clear", s.clear)
	mux.HandleFunc("GET /api/models", s.models)
	mux.HandleFunc("POST /api/model", s.setModel)
	mux.HandleFunc("POST /api/effort", s.setEffort)
	mux.HandleFunc("POST /api/undo", s.undo)
	mux.HandleFunc("GET /api/files", s.files)
	mux.HandleFunc("GET /api/file", s.file)
	mux.HandleFunc("GET /api/git", s.gitStatus)
	mux.HandleFunc("GET /api/git/diff", s.gitDiff)
	mux.HandleFunc("POST /api/git/stage", s.gitStage)
	mux.HandleFunc("POST /api/git/commit", s.gitCommit)
	s.mux = mux
	return s
}

// forwarder holds the agent's events until the session exists.
type forwarder struct {
	mu     sync.Mutex
	to     func(agent.Event)
	queued []agent.Event
}

func (f *forwarder) emit(ev agent.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.to == nil {
		f.queued = append(f.queued, ev)
		return
	}
	f.to(ev)
}

func (f *forwarder) set(to func(agent.Event)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.to = to
	for _, ev := range f.queued {
		to(ev)
	}
	f.queued = nil
}

// Emit passes an agent event to the window.
func (s *Session) Emit(ev agent.Event) { s.broadcast(convert(ev)) }

// Backlog returns the events so far, for a window that reloads.
func (s *Session) Backlog() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.history))
	for i, b := range s.history {
		out[i] = string(b)
	}
	return out
}

// Call runs one request of the window against the session, in process:
// the same handlers serve every action.
func (s *Session) Call(method, path string, body []byte) (int, []byte) {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec.Code, bytes.TrimSpace(rec.Body.Bytes())
}

// Root is the session's project.
func (s *Session) Root() string { return s.app.Root }

// Close ends the turn that runs and the session.
func (s *Session) Close() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.app.Close()
}

func (s *Session) broadcast(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.history = append(s.history, data)
	if len(s.history) > 5000 {
		s.history = s.history[len(s.history)-4000:]
	}
	s.mu.Unlock()
	if s.emit != nil {
		s.emit(data)
	}
}

// Approve implements agent.Approver: the window answers.
func (s *Session) Approve(ctx context.Context, req agent.ApprovalRequest) (agent.ApprovalResponse, error) {
	s.mu.Lock()
	s.nextID++
	id := fmt.Sprintf("a%d", s.nextID)
	reply := make(chan agent.ApprovalResponse, 1)
	s.pending[id] = reply
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()
	s.broadcast(map[string]any{"kind": "approval", "id": id, "tool": req.Tool, "callId": req.CallID, "summary": req.Action.Summary,
		"risk": req.Action.Risk.String(), "reasons": req.Action.Reasons, "preview": req.Action.Preview, "reason": req.Reason,
		"input": json.RawMessage(nonEmpty(req.Input)), "always": req.Action.RuleHint != ""})
	select {
	case r := <-reply:
		s.broadcast(map[string]any{"kind": "approved", "id": id, "allow": r.Allow})
		return r, nil
	case <-ctx.Done():
		s.broadcast(map[string]any{"kind": "approved", "id": id, "allow": false})
		return agent.ApprovalResponse{}, ctx.Err()
	}
}

func (s *Session) ask(ctx context.Context, q tools.Question) (string, error) {
	s.mu.Lock()
	s.nextID++
	id := fmt.Sprintf("q%d", s.nextID)
	reply := make(chan string, 1)
	s.answers[id] = reply
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.answers, id)
		s.mu.Unlock()
	}()
	s.broadcast(map[string]any{"kind": "question", "id": id, "text": q.Text, "options": q.Options})
	select {
	case a := <-reply:
		s.broadcast(map[string]any{"kind": "answered", "id": id})
		if a == "" {
			return "", errors.New("the user dismissed the question")
		}
		return a, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func nonEmpty(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("null")
	}
	return b
}

func (s *Session) info(w http.ResponseWriter, _ *http.Request) {
	a := s.app
	tf := ""
	if a.Facts.Terraform != nil {
		tf = a.Facts.Terraform.Display()
	}
	usage, cost, _ := a.Agent.Usage()
	s.mu.Lock()
	busy := s.cancel != nil
	s.mu.Unlock()
	writeJSON(w, map[string]any{
		"effort": a.Agent.Effort(), "efforts": a.Model.EffortLevels,
		"version": buildinfo.Version, "root": a.Root, "workDir": a.WorkDir, "model": a.ModelKey, "target": a.Target(),
		"terraform": tf, "branch": a.Facts.GitBranch, "scanners": a.Facts.Scanners, "busy": busy,
		"usage": usage, "cost": cost, "trusted": a.Trusted,
	})
}

func (s *Session) prompt(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil || strings.TrimSpace(in.Text) == "" {
		http.Error(w, "empty prompt", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		http.Error(w, "a turn is running; stop it first", http.StatusConflict)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.mu.Unlock()
	s.broadcast(map[string]any{"kind": "user", "text": in.Text})
	go func() {
		defer func() {
			s.mu.Lock()
			s.cancel = nil
			s.mu.Unlock()
			cancel()
			s.broadcast(map[string]any{"kind": "idle"})
		}()
		if err := s.app.Agent.Run(ctx, in.Text); err != nil && !errors.Is(err, context.Canceled) {
			s.broadcast(map[string]any{"kind": "error", "text": err.Error()})
		}
	}()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Session) cancelTurn(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Session) approve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID       string `json:"id"`
		Allow    bool   `json:"allow"`
		Always   bool   `json:"always"`
		Feedback string `json:"feedback"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	reply, ok := s.pending[in.ID]
	s.mu.Unlock()
	if !ok {
		http.Error(w, "no such approval", http.StatusNotFound)
		return
	}
	reply <- agent.ApprovalResponse{Allow: in.Allow, Always: in.Allow && in.Always, Feedback: in.Feedback}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Session) answer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID     string `json:"id"`
		Answer string `json:"answer"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	reply, ok := s.answers[in.ID]
	s.mu.Unlock()
	if !ok {
		http.Error(w, "no such question", http.StatusNotFound)
		return
	}
	reply <- in.Answer
	w.WriteHeader(http.StatusNoContent)
}

func (s *Session) clear(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	busy := s.cancel != nil
	if !busy {
		s.history = nil
	}
	s.mu.Unlock()
	if busy {
		http.Error(w, "a turn is running; stop it first", http.StatusConflict)
		return
	}
	s.app.Agent.Clear()
	s.broadcast(map[string]any{"kind": "cleared"})
	w.WriteHeader(http.StatusNoContent)
}

// models lists every model the keys and local servers offer.
func (s *Session) models(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	writeJSON(w, ModelList(ctx, s.app.Cfg, s.app.Home))
}

// ModelRow is one model the interface offers.
type ModelRow struct {
	Model         string  `json:"model"`
	Name          string  `json:"name,omitempty"`
	ContextWindow int     `json:"context_window,omitempty"`
	InputPrice    float64 `json:"input_price,omitempty"`
	OutputPrice   float64 `json:"output_price,omitempty"`
}

// ModelList asks every provider with a key and every running local
// server for its models, and keeps them for later sessions.
func ModelList(ctx context.Context, cfg *config.Config, home string) []ModelRow {
	listings := providers.AvailableModels(ctx, cfg)
	_ = providers.SaveModelCache(home, listings)
	rows := []ModelRow{}
	for _, l := range listings {
		for _, m := range l.Models {
			row := ModelRow{Model: m.Key(), Name: m.Name, ContextWindow: m.ContextWindow}
			if m.PriceKnown {
				row.InputPrice, row.OutputPrice = round2(m.InputPrice), round2(m.OutputPrice)
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func round2(v float64) float64 { return float64(int(v*100+0.5)) / 100 }

// setModel switches the session's model and keeps it as the user's.
func (s *Session) setModel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model string `json:"model"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil || strings.TrimSpace(in.Model) == "" {
		http.Error(w, "no model", http.StatusBadRequest)
		return
	}
	if err := s.app.SetModel(strings.TrimSpace(in.Model)); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	_ = config.SetUserValue(s.app.Home, "model", s.app.ModelKey)
	writeJSON(w, map[string]any{"model": s.app.ModelKey})
}

// setEffort sets the reasoning effort for the next turns.
func (s *Session) setEffort(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Effort string `json:"effort"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if in.Effort != "" && !slices.Contains(s.app.Model.EffortLevels, in.Effort) {
		http.Error(w, fmt.Sprintf("%s does not take effort %q", s.app.ModelKey, in.Effort), http.StatusBadRequest)
		return
	}
	s.app.Agent.SetEffort(in.Effort)
	writeJSON(w, map[string]any{"effort": in.Effort})
}

// undo puts back the files the last turn changed, as /undo does in the
// terminal, and tells the agent to read them again.
func (s *Session) undo(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	busy := s.cancel != nil
	s.mu.Unlock()
	if busy {
		http.Error(w, "a turn is running; stop it first", http.StatusConflict)
		return
	}
	restored, removed, err := s.app.Env.Checkpoints.UndoTurn()
	if env := s.app.Agent.Env(); env != nil && err != nil {
		restored, removed, err = env.Checkpoints.UndoTurn()
	}
	if errors.Is(err, tools.ErrNothingToUndo) {
		http.Error(w, "nothing to undo", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	rel := func(files []string) []string {
		out := []string{}
		for _, f := range files {
			out = append(out, s.app.Env.Rel(f))
		}
		slices.Sort(out)
		return out
	}
	r, m := rel(restored), rel(removed)
	s.app.Agent.Remind("The user reverted your last changes: " + strings.Join(append(append([]string{}, r...), m...), ", ") + ". Re-read these files before editing them again.")
	s.broadcast(map[string]any{"kind": "undone", "restored": r, "removed": m})
	writeJSON(w, map[string]any{"restored": r, "removed": m})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
