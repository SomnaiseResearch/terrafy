// Package hooks runs user-configured commands around agent events. The
// configuration, stdin JSON and exit code conventions follow Claude Code's
// hooks, so existing hook scripts work unchanged.
package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/proc"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// Event names.
const (
	SessionStart     = "SessionStart"
	UserPromptSubmit = "UserPromptSubmit"
	PreToolUse       = "PreToolUse"
	PostToolUse      = "PostToolUse"
	Stop             = "Stop"
)

// Runner executes hooks.
type Runner struct {
	cfg            map[string][]config.HookMatcher
	SessionID      string
	TranscriptPath string
	Cwd            string
	Mode           func() string
}

// New creates a runner. Nil when no hooks are configured.
func New(cfg map[string][]config.HookMatcher, sessionID, transcript, cwd string, mode func() string) *Runner {
	if len(cfg) == 0 {
		return nil
	}
	return &Runner{cfg: cfg, SessionID: sessionID, TranscriptPath: transcript, Cwd: cwd, Mode: mode}
}

// toolAliases maps our tool names to the names Claude Code hooks match on.
var toolAliases = map[string]string{
	"bash": "Bash", "read": "Read", "write": "Write", "edit": "Edit", "glob": "Glob",
	"grep": "Grep", "ls": "LS", "web_fetch": "WebFetch", "todo_write": "TodoWrite",
}

func matches(pattern, tool string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	names := []string{tool}
	if alias, ok := toolAliases[tool]; ok {
		names = append(names, alias)
	}
	re, err := regexp.Compile("^(?:" + pattern + ")$")
	for _, n := range names {
		if err == nil && re.MatchString(n) {
			return true
		}
		if strings.EqualFold(pattern, n) {
			return true
		}
	}
	return false
}

type output struct {
	Continue      *bool  `json:"continue"`
	StopReason    string `json:"stopReason"`
	SystemMessage string `json:"systemMessage"`
	Decision      string `json:"decision"`
	Reason        string `json:"reason"`
	HookSpecific  *struct {
		PermissionDecision       string          `json:"permissionDecision"`
		PermissionDecisionReason string          `json:"permissionDecisionReason"`
		UpdatedInput             json.RawMessage `json:"updatedInput"`
		AdditionalContext        string          `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

func (r *Runner) run(ctx context.Context, event, tool string, payload map[string]any) agent.HookResult {
	var res agent.HookResult
	if r == nil {
		return res
	}
	payload["session_id"] = r.SessionID
	payload["transcript_path"] = r.TranscriptPath
	payload["cwd"] = r.Cwd
	payload["hook_event_name"] = event
	if r.Mode != nil {
		payload["permission_mode"] = r.Mode()
	}
	input, _ := json.Marshal(payload)
	var contexts []string
	for _, m := range r.cfg[event] {
		if tool != "" && !matches(m.Matcher, tool) {
			continue
		}
		for _, h := range m.Hooks {
			if h.Command == "" || (h.Type != "" && h.Type != "command") {
				continue
			}
			code, stdout, stderr := r.exec(ctx, h, input)
			switch code {
			case 0:
				out := strings.TrimSpace(stdout)
				var o output
				if strings.HasPrefix(out, "{") && json.Unmarshal([]byte(out), &o) == nil {
					applyOutput(&res, o)
				} else if out != "" && (event == UserPromptSubmit || event == SessionStart) {
					contexts = append(contexts, out)
				}
			case 2:
				reason := strings.TrimSpace(stderr)
				if reason == "" {
					reason = "blocked by hook " + h.Command
				}
				d := agent.HookBlock
				if event == PreToolUse {
					d = agent.HookDeny
				}
				decide(&res, d, reason)
			default:
				msg := strings.TrimSpace(stderr)
				if msg == "" {
					msg = fmt.Sprintf("exit code %d", code)
				}
				res.Messages = append(res.Messages, fmt.Sprintf("Hook %q failed: %s", h.Command, msg))
			}
		}
	}
	if len(contexts) > 0 {
		if res.Context != "" {
			contexts = append([]string{res.Context}, contexts...)
		}
		res.Context = strings.Join(contexts, "\n")
	}
	return res
}

// decide records a hook's decision unless an earlier hook of the same
// event decided more strictly: deny wins over ask, ask over allow,
// whatever order the hooks run in.
func decide(res *agent.HookResult, d agent.HookDecision, reason string) {
	if d.Stronger(res.Decision) {
		res.Decision, res.Reason = d, reason
	}
}

func applyOutput(res *agent.HookResult, o output) {
	if o.SystemMessage != "" {
		res.Messages = append(res.Messages, o.SystemMessage)
	}
	// "continue": false ends the turn (as in Claude Code); for a stop
	// hook that means letting the agent stop, not keeping it working.
	if o.Continue != nil && !*o.Continue {
		res.Halt = true
		if o.StopReason != "" {
			res.Reason = o.StopReason
		}
	}
	switch o.Decision {
	case "block":
		decide(res, agent.HookBlock, o.Reason)
	case "approve":
		decide(res, agent.HookAllow, o.Reason)
	}
	if hs := o.HookSpecific; hs != nil {
		switch hs.PermissionDecision {
		case "allow":
			decide(res, agent.HookAllow, hs.PermissionDecisionReason)
		case "deny":
			decide(res, agent.HookDeny, hs.PermissionDecisionReason)
		case "ask":
			decide(res, agent.HookAsk, hs.PermissionDecisionReason)
		}
		if len(hs.UpdatedInput) > 0 {
			res.UpdatedInput = hs.UpdatedInput
		}
		if hs.AdditionalContext != "" {
			res.Context = hs.AdditionalContext
		}
	}
}

func (r *Runner) exec(ctx context.Context, h config.HookCommand, input []byte) (int, string, string) {
	timeout := time.Duration(h.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "/bin/sh", "-c", h.Command)
	cmd.Dir = r.Cwd
	cmd.Env = append(os.Environ(), brand.EnvVar("PROJECT_DIR")+"="+r.Cwd, "CLAUDE_PROJECT_DIR="+r.Cwd)
	cmd.Stdin = bytes.NewReader(input)
	// A hook's children (cmd | tee, a background job) must not keep the
	// agent waiting past the timeout, and its output is capped.
	proc.Group(cmd)
	out, errb := &capped{max: maxHookOutput}, &capped{max: maxHookOutput}
	cmd.Stdout, cmd.Stderr = out, errb
	err := cmd.Run()
	if cctx.Err() == context.DeadlineExceeded {
		return 1, out.String(), "timed out after " + timeout.String()
	}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), out.String(), errb.String()
		}
		return 1, out.String(), err.Error()
	}
	return 0, out.String(), errb.String()
}

// maxHookOutput caps what one hook may print.
const maxHookOutput = 1 << 20

// capped keeps the first max bytes written to it.
type capped struct {
	buf bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (c *capped) String() string { return c.buf.String() }

// SessionStart implements agent.Hooks.
func (r *Runner) SessionStart(ctx context.Context, source string) agent.HookResult {
	return r.run(ctx, SessionStart, "", map[string]any{"source": source})
}

// UserPromptSubmit implements agent.Hooks.
func (r *Runner) UserPromptSubmit(ctx context.Context, prompt string) agent.HookResult {
	return r.run(ctx, UserPromptSubmit, "", map[string]any{"prompt": prompt})
}

// PreToolUse implements agent.Hooks.
func (r *Runner) PreToolUse(ctx context.Context, tool string, input json.RawMessage) agent.HookResult {
	return r.run(ctx, PreToolUse, tool, map[string]any{"tool_name": tool, "tool_input": json.RawMessage(input)})
}

// PostToolUse implements agent.Hooks.
func (r *Runner) PostToolUse(ctx context.Context, tool string, input json.RawMessage, result *tools.Result) agent.HookResult {
	resp := map[string]any{"content": result.Content, "is_error": result.IsError}
	return r.run(ctx, PostToolUse, tool, map[string]any{"tool_name": tool, "tool_input": json.RawMessage(input), "tool_response": resp})
}

// Stop implements agent.Hooks.
func (r *Runner) Stop(ctx context.Context, active bool) agent.HookResult {
	return r.run(ctx, Stop, "", map[string]any{"stop_hook_active": active})
}
