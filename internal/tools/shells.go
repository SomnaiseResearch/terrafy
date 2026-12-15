package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Shells are the commands started in the background (bash with
// run_in_background). They run on between turns until they end, are
// stopped with kill_shell, or Terrafy exits; the agent reads their new
// output with shell_output.
type Shells struct {
	mu   sync.Mutex
	seq  int
	list []*Shell
	// OnExit is called when a shell ends by itself or is stopped.
	OnExit func(*Shell)
}

// NewShells creates an empty set.
func NewShells() *Shells { return &Shells{} }

// Shell is one background command.
type Shell struct {
	ID          string
	Command     string
	Description string
	Started     time.Time

	out    *tailBuffer
	cancel context.CancelFunc
	done   chan struct{}

	mu       sync.Mutex
	read     int // bytes of output already returned
	ended    time.Time
	exitCode int
	stopped  bool
}

// tailBuffer keeps the last maxShellOutput bytes of a shell's output and
// counts everything written, so a reader knows what it missed.
type tailBuffer struct {
	mu    sync.Mutex
	buf   []byte
	total int
}

const maxShellOutput = 1 << 20

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.total += len(p)
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - maxShellOutput; over > 0 {
		b.buf = append([]byte(nil), b.buf[over:]...)
	}
	return len(p), nil
}

// since returns the output after the first n bytes and the new total;
// dropped is how much of it no longer fits in the buffer.
func (b *tailBuffer) since(n int) (text string, total, dropped int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	start := len(b.buf) - (b.total - n)
	if start < 0 {
		dropped = -start
		start = 0
	}
	return string(b.buf[start:]), b.total, dropped
}

// Start runs command in the background, in the sandbox and process group a
// foreground command gets.
func (s *Shells) Start(env *Env, command, description string) (*Shell, error) {
	ctx, cancel := context.WithCancel(context.Background())
	shell := "/bin/bash"
	if _, err := os.Stat(shell); err != nil {
		shell = "sh"
	}
	prog, args := env.Sandbox.Command(shell, command)
	cmd := exec.CommandContext(ctx, prog, args...)
	cmd.Dir = env.WorkDir
	cmd.Env = append(CommandEnv(env.ExtraEnv), env.ShellEnv...)
	setProcessGroup(cmd)
	sh := &Shell{Command: command, Description: description, Started: time.Now(), out: &tailBuffer{}, cancel: cancel, done: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = sh.out, sh.out
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	s.mu.Lock()
	s.seq++
	sh.ID = fmt.Sprintf("shell-%d", s.seq)
	s.list = append(s.list, sh)
	s.mu.Unlock()
	go func() {
		err := cmd.Wait()
		code := 0
		if err != nil {
			code = -1
			if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() >= 0 {
				code = ee.ExitCode()
			}
		}
		sh.mu.Lock()
		sh.ended, sh.exitCode = time.Now(), code
		sh.mu.Unlock()
		close(sh.done)
		cancel()
		s.mu.Lock()
		onExit := s.OnExit
		s.mu.Unlock()
		if onExit != nil {
			onExit(sh)
		}
	}()
	return sh, nil
}

// Get finds a shell by id.
func (s *Shells) Get(id string) (*Shell, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sh := range s.list {
		if strings.EqualFold(sh.ID, strings.TrimSpace(id)) {
			return sh, true
		}
	}
	return nil, false
}

// List returns every shell of the session, oldest first.
func (s *Shells) List() []*Shell {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*Shell(nil), s.list...)
}

// Running counts the shells that have not ended.
func (s *Shells) Running() int {
	if s == nil {
		return 0
	}
	n := 0
	for _, sh := range s.List() {
		if sh.Running() {
			n++
		}
	}
	return n
}

// StopAll stops every running shell and waits briefly for them; Terrafy
// leaves none behind when it exits.
func (s *Shells) StopAll() {
	if s == nil {
		return
	}
	for _, sh := range s.List() {
		sh.Stop()
	}
	for _, sh := range s.List() {
		select {
		case <-sh.done:
		case <-time.After(10 * time.Second):
		}
	}
}

// Running reports whether the shell has not ended.
func (sh *Shell) Running() bool {
	select {
	case <-sh.done:
		return false
	default:
		return true
	}
}

// Stop ends the shell's process group (SIGTERM, then SIGKILL).
func (sh *Shell) Stop() {
	if !sh.Running() {
		return
	}
	sh.mu.Lock()
	sh.stopped = true
	sh.mu.Unlock()
	sh.cancel()
}

// Wait waits until the shell ends or d passes, and reports whether it ended.
func (sh *Shell) Wait(d time.Duration) bool {
	select {
	case <-sh.done:
		return true
	case <-time.After(d):
		return false
	}
}

// Status describes the shell: running for how long, or how it ended.
func (sh *Shell) Status() string {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.ended.IsZero() {
		return "running for " + roundDuration(time.Since(sh.Started))
	}
	took := roundDuration(sh.ended.Sub(sh.Started))
	switch {
	case sh.stopped:
		return "stopped after " + took
	case sh.exitCode == 0:
		return "exited with code 0 after " + took
	}
	return fmt.Sprintf("exited with code %d after %s", sh.exitCode, took)
}

// NewOutput returns the output since the last call and marks it read.
func (sh *Shell) NewOutput() string {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	text, total, dropped := sh.out.since(sh.read)
	sh.read = total
	text = StripANSI(text)
	if dropped > 0 {
		text = fmt.Sprintf("[%d bytes of earlier output were dropped]\n", dropped) + text
	}
	return text
}

// Tail returns the last n lines of the output without marking them read.
func (sh *Shell) Tail(n int) string {
	text, _, _ := sh.out.since(0)
	lines := strings.Split(strings.TrimRight(StripANSI(text), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func roundDuration(d time.Duration) string { return d.Round(time.Second).String() }

// ShellOutputTool reads the new output of a background shell.
type ShellOutputTool struct{}

func (ShellOutputTool) Name() string { return "shell_output" }
func (ShellOutputTool) Description() string {
	return "Read the output a background shell (bash with run_in_background) wrote since the last read, and whether it still runs. " +
		"With wait, wait up to that many seconds (at most 600) for the shell to end first."
}
func (ShellOutputTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"id":{"type":"string","description":"The shell id, such as shell-1"},
"wait":{"type":"integer","description":"Seconds to wait for the shell to end before reading (0 to 600)"}},
"required":["id"],"additionalProperties":false}`)
}
func (ShellOutputTool) Kind() Kind         { return KindRead }
func (ShellOutputTool) ParallelSafe() bool { return true }
func (ShellOutputTool) Describe(env *Env, input json.RawMessage) (Action, error) {
	var in struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(input, &in)
	return Action{Tool: "shell_output", Kind: KindRead, Risk: RiskSafe, Summary: "Read the output of " + in.ID}, nil
}

func (ShellOutputTool) Run(ctx context.Context, env *Env, input json.RawMessage) *Result {
	var in struct {
		ID   string `json:"id"`
		Wait int    `json:"wait"`
	}
	if err := Decode(input, &in); err != nil {
		return Errorf("%v", err)
	}
	sh, err := findShell(env, in.ID)
	if err != nil {
		return Errorf("%v", err)
	}
	if in.Wait > 0 {
		select {
		case <-sh.done:
		case <-ctx.Done():
		case <-time.After(time.Duration(min(in.Wait, 600)) * time.Second):
		}
	}
	out := strings.TrimRight(sh.NewOutput(), "\n")
	if out == "" {
		out = "(no new output)"
	}
	status := sh.Status()
	content := env.Limit(hideProtectedLines(env, out)) + "\n\n[" + sh.ID + " " + status + "]"
	return &Result{Content: content, Summary: sh.ID + " " + status}
}

// KillShellTool stops a background shell.
type KillShellTool struct{}

func (KillShellTool) Name() string { return "kill_shell" }
func (KillShellTool) Description() string {
	return "Stop a background shell (bash with run_in_background) and its child processes."
}
func (KillShellTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"id":{"type":"string","description":"The shell id, such as shell-1"}},
"required":["id"],"additionalProperties":false}`)
}

// Kind is meta: it only stops a process this session started.
func (KillShellTool) Kind() Kind { return KindMeta }
func (KillShellTool) Describe(env *Env, input json.RawMessage) (Action, error) {
	var in struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(input, &in)
	return Action{Tool: "kill_shell", Kind: KindMeta, Risk: RiskSafe, Summary: "Stop " + in.ID}, nil
}

func (KillShellTool) Run(ctx context.Context, env *Env, input json.RawMessage) *Result {
	var in struct {
		ID string `json:"id"`
	}
	if err := Decode(input, &in); err != nil {
		return Errorf("%v", err)
	}
	sh, err := findShell(env, in.ID)
	if err != nil {
		return Errorf("%v", err)
	}
	if !sh.Running() {
		return &Result{Content: sh.ID + " already " + sh.Status() + ".", Summary: sh.ID + " " + sh.Status()}
	}
	sh.Stop()
	sh.Wait(20 * time.Second)
	return &Result{Content: sh.ID + " " + sh.Status() + ".", Summary: "stopped " + sh.ID}
}

func findShell(env *Env, id string) (*Shell, error) {
	if env.Shells == nil {
		return nil, fmt.Errorf("background shells are not available here")
	}
	sh, ok := env.Shells.Get(id)
	if !ok {
		var ids []string
		for _, s := range env.Shells.List() {
			ids = append(ids, s.ID)
		}
		if len(ids) == 0 {
			return nil, fmt.Errorf("no background shell %q: none was started", id)
		}
		return nil, fmt.Errorf("no background shell %q; the shells are %s", id, strings.Join(ids, ", "))
	}
	return sh, nil
}
