// Package webui serves Terrafy's interface in the browser: the
// conversation with streaming text, tool calls with their results drawn
// (plans, virtual plans, gate stages), approvals and questions, the
// workspace and the session's cost. It listens on the loopback address
// only and every request carries a secret token, so other local users,
// other origins and DNS rebinding cannot reach it.
package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

//go:embed static
var static embed.FS

// cookieName carries the session token after the first request.
const cookieName = "terrafy_ui"

// Server is one session in the browser.
type Server struct {
	app   *app.App
	token string

	mu       sync.Mutex
	clients  map[chan []byte]bool
	history  [][]byte // events so far, replayed to a new tab
	cancel   context.CancelFunc
	pending  map[string]chan agent.ApprovalResponse
	answers  map[string]chan string
	nextID   int
	shutdown context.CancelFunc
}

// New wires a server to a session: its events, approvals and questions go
// to the browser.
func New(a *app.App) (*Server, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	s := &Server{app: a, token: hex.EncodeToString(buf), clients: map[chan []byte]bool{},
		pending: map[string]chan agent.ApprovalResponse{}, answers: map[string]chan string{}}
	a.Agent.SetApprover(s)
	if env := a.Agent.Env(); env != nil {
		env.Ask = s.ask
	}
	return s, nil
}

// Emit sends an agent event to every open tab.
func (s *Server) Emit(ev agent.Event) { s.broadcast(convert(ev)) }

// Token is the secret the first URL carries.
func (s *Server) Token() string { return s.token }

func (s *Server) broadcast(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = append(s.history, data)
	if len(s.history) > 5000 {
		s.history = s.history[len(s.history)-4000:]
	}
	for c := range s.clients {
		select {
		case c <- data:
		default: // a tab that cannot keep up loses events, not the session
		}
	}
}

// Approve implements agent.Approver: the browser answers.
func (s *Server) Approve(ctx context.Context, req agent.ApprovalRequest) (agent.ApprovalResponse, error) {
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

func (s *Server) ask(ctx context.Context, q tools.Question) (string, error) {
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

// Handler serves the interface and its API.
func (s *Server) Handler() http.Handler {
	files, _ := fs.Sub(static, "static")
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServer(http.FS(files)))
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /api/info", s.info)
	mux.HandleFunc("POST /api/prompt", s.prompt)
	mux.HandleFunc("POST /api/cancel", s.cancelTurn)
	mux.HandleFunc("POST /api/approve", s.approve)
	mux.HandleFunc("POST /api/answer", s.answer)
	mux.HandleFunc("POST /api/clear", s.clear)
	return s.guard(mux)
}

// guard admits only loopback hosts, the session's token (from the first
// URL, then a cookie) and, for changes, the interface's own origin.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" && host != "[::1]" {
			http.Error(w, "this interface answers on the loopback address only", http.StatusForbidden)
			return
		}
		if t := r.URL.Query().Get("token"); t != "" {
			if !s.tokenOK(t) {
				http.Error(w, "wrong token", http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil || !s.tokenOK(c.Value) {
			http.Error(w, "open the address terrafy ui printed: it carries the session's token", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
				http.Error(w, "cross-origin request", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) tokenOK(t string) bool {
	return subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1
}

// events streams server-sent events: everything so far, then live.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	c := make(chan []byte, 512)
	s.mu.Lock()
	backlog := append([][]byte{}, s.history...)
	s.clients[c] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		s.mu.Unlock()
	}()
	for _, data := range backlog {
		fmt.Fprintf(w, "data: %s\n\n", data)
	}
	flusher.Flush()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case data := <-c:
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) info(w http.ResponseWriter, _ *http.Request) {
	a := s.app
	tf := ""
	if a.Facts.Terraform != nil {
		tf = a.Facts.Terraform.Display()
	}
	usage, cost, _ := a.Agent.Usage()
	writeJSON(w, map[string]any{
		"version": buildinfo.Version, "root": a.Root, "workDir": a.WorkDir, "model": a.ModelKey, "target": a.Target(),
		"terraform": tf, "branch": a.Facts.GitBranch, "scanners": a.Facts.Scanners, "busy": a.Agent.Busy(),
		"usage": usage, "cost": cost, "trusted": a.Trusted,
	})
}

func (s *Server) prompt(w http.ResponseWriter, r *http.Request) {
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
		}()
		if err := s.app.Agent.Run(ctx, in.Text); err != nil && !errors.Is(err, context.Canceled) {
			s.broadcast(map[string]any{"kind": "error", "text": err.Error()})
		}
		s.broadcast(map[string]any{"kind": "idle"})
	}()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) cancelTurn(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) clear(w http.ResponseWriter, _ *http.Request) {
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

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Listen opens a loopback port: the given one, or any free one for 0.
func Listen(port int) (net.Listener, error) {
	return net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
}
