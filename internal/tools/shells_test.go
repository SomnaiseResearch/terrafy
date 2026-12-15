package tools

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func shellEnv(t *testing.T) *Env {
	t.Helper()
	dir := t.TempDir()
	return &Env{Root: dir, WorkDir: dir, Files: NewFileTracker(), Checkpoints: NewCheckpoints(), OutputLimit: 1 << 20, Shells: NewShells()}
}

// TestBackgroundShellLifecycle: a shell runs on its own, its output is read
// in pieces, its end is reported once, and stopping ends a long command.
func TestBackgroundShellLifecycle(t *testing.T) {
	env := shellEnv(t)
	var exits atomic.Int32
	env.Shells.OnExit = func(*Shell) { exits.Add(1) }
	sh, err := env.Shells.Start(env, "printf 'first\\n'; sleep 0.3; printf 'second\\n'; exit 3", "two lines")
	if err != nil {
		t.Fatal(err)
	}
	if sh.ID != "shell-1" || env.Shells.Running() != 1 {
		t.Fatalf("id %s, running %d", sh.ID, env.Shells.Running())
	}
	if !sh.Wait(10 * time.Second) {
		t.Fatal("the shell did not end")
	}
	if out := sh.NewOutput(); out != "first\nsecond\n" {
		t.Fatalf("output %q", out)
	}
	if out := sh.NewOutput(); out != "" {
		t.Fatalf("read twice: %q", out)
	}
	if st := sh.Status(); !strings.HasPrefix(st, "exited with code 3") {
		t.Fatalf("status %q", st)
	}
	long, err := env.Shells.Start(env, "sleep 30", "")
	if err != nil {
		t.Fatal(err)
	}
	long.Stop()
	if !long.Wait(15*time.Second) || !strings.HasPrefix(long.Status(), "stopped after") {
		t.Fatalf("stop: %q", long.Status())
	}
	deadline := time.Now().Add(5 * time.Second)
	for exits.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if exits.Load() != 2 || env.Shells.Running() != 0 {
		t.Fatalf("exits %d, running %d", exits.Load(), env.Shells.Running())
	}
}

// TestShellOutputKeepsTheTail: a reader that falls behind gets the newest
// output and how much it missed.
func TestShellOutputKeepsTheTail(t *testing.T) {
	b := &tailBuffer{}
	chunk := strings.Repeat("x", maxShellOutput/2)
	for range 3 {
		_, _ = b.Write([]byte(chunk))
	}
	text, total, dropped := b.since(0)
	if total != 3*len(chunk) || dropped != len(chunk) || len(text) != maxShellOutput {
		t.Fatalf("total %d, dropped %d, kept %d", total, dropped, len(text))
	}
}

// TestBashInTheBackground: bash with run_in_background returns a shell id
// at once; shell_output waits for the end and kill_shell stops a shell.
func TestBashInTheBackground(t *testing.T) {
	env := shellEnv(t)
	run := func(tool Tool, in map[string]any) *Result {
		raw, _ := json.Marshal(in)
		return tool.Run(t.Context(), env, raw)
	}
	start := time.Now()
	res := run(BashTool{}, map[string]any{"command": "sleep 0.5; echo done", "run_in_background": true})
	if res.IsError || !strings.Contains(res.Content, "Started shell-1") || time.Since(start) > 400*time.Millisecond {
		t.Fatalf("start: %+v after %s", res, time.Since(start))
	}
	out := run(ShellOutputTool{}, map[string]any{"id": "shell-1", "wait": 10})
	if !strings.Contains(out.Content, "done") || !strings.Contains(out.Content, "[shell-1 exited with code 0") {
		t.Fatalf("output: %q", out.Content)
	}
	run(BashTool{}, map[string]any{"command": "sleep 30", "run_in_background": true})
	if res := run(KillShellTool{}, map[string]any{"id": "shell-2"}); !strings.Contains(res.Content, "stopped after") {
		t.Fatalf("kill: %q", res.Content)
	}
	if res := run(ShellOutputTool{}, map[string]any{"id": "shell-9"}); !res.IsError || !strings.Contains(res.Content, "shell-1, shell-2") {
		t.Fatalf("unknown id: %q", res.Content)
	}
	env.Shells = nil
	if res := run(BashTool{}, map[string]any{"command": "true", "run_in_background": true}); !res.IsError {
		t.Fatal("a background command ran without a shell registry")
	}
}
