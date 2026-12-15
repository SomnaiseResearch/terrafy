//go:build unix

package hooks

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/config"
)

func runner(t *testing.T, event string, commands ...config.HookCommand) *Runner {
	t.Helper()
	return New(map[string][]config.HookMatcher{event: {{Matcher: "*", Hooks: commands}}}, "s", "", t.TempDir(), nil)
}

// TestDenyWinsOverAllow: a later hook's approval does not undo an earlier
// hook's refusal, and an ask outranks an allow.
func TestDenyWinsOverAllow(t *testing.T) {
	allow := config.HookCommand{Command: `echo '{"hookSpecificOutput":{"permissionDecision":"allow"}}'`}
	deny := config.HookCommand{Command: `echo 'no' >&2; exit 2`}
	ask := config.HookCommand{Command: `echo '{"hookSpecificOutput":{"permissionDecision":"ask","permissionDecisionReason":"check it"}}'`}
	ctx := context.Background()
	if got := runner(t, PreToolUse, deny, allow).PreToolUse(ctx, "bash", json.RawMessage(`{}`)); got.Decision != agent.HookDeny {
		t.Errorf("deny then allow: %v, want deny", got.Decision)
	}
	if got := runner(t, PreToolUse, allow, ask).PreToolUse(ctx, "bash", json.RawMessage(`{}`)); got.Decision != agent.HookAsk || got.Reason != "check it" {
		t.Errorf("allow then ask: %v %q, want ask", got.Decision, got.Reason)
	}
}

// TestContinueFalseEndsTheTurn: {"continue": false} ends the turn; for a
// stop hook it must not keep the agent working.
func TestContinueFalseEndsTheTurn(t *testing.T) {
	stop := config.HookCommand{Command: `echo '{"continue": false, "stopReason": "done for today"}'`}
	got := runner(t, Stop, stop).Stop(context.Background(), false)
	if !got.Halt || got.Decision == agent.HookBlock || got.Reason != "done for today" {
		t.Errorf("stop hook with continue false: %+v", got)
	}
}

// TestHookTimeoutStopsChildren: a hook whose child keeps the output pipe
// open must not block the agent past its timeout.
func TestHookTimeoutStopsChildren(t *testing.T) {
	slow := config.HookCommand{Command: `sleep 30 | cat`, Timeout: 1}
	start := time.Now()
	got := runner(t, PreToolUse, slow).PreToolUse(context.Background(), "bash", json.RawMessage(`{}`))
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("the hook took %s despite a 1 s timeout", d)
	}
	if len(got.Messages) == 0 {
		t.Error("the timeout was not reported")
	}
}
