// Package permission decides whether a tool action may run, must be
// confirmed by the user, or is refused.
package permission

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/SomnaiseResearch/terra/internal/tools"
)

// Mode is the session's permission mode.
type Mode string

const (
	// ModeDefault asks before edits and commands that are not read-only.
	ModeDefault Mode = "default"
	// ModeAcceptEdits applies file edits without asking.
	ModeAcceptEdits Mode = "accept-edits"
	// ModePlan is read-only: the agent investigates and proposes a plan.
	ModePlan Mode = "plan"
	// ModeAuto runs normal actions without asking; dangerous ones still ask
	// and forbidden ones stay forbidden.
	ModeAuto Mode = "auto"
)

// Modes lists the modes in cycling order.
var Modes = []Mode{ModeDefault, ModeAcceptEdits, ModePlan, ModeAuto}

// ParseMode validates a mode name.
func ParseMode(s string) (Mode, error) {
	switch Mode(s) {
	case ModeDefault, ModeAcceptEdits, ModePlan, ModeAuto:
		return Mode(s), nil
	case "":
		return ModeDefault, nil
	case "yolo", "bypass":
		return ModeAuto, nil
	}
	return "", fmt.Errorf("unknown permission mode %q (use default, accept-edits, plan or auto)", s)
}

// Decision is the outcome of a check.
type Decision int

const (
	Allow Decision = iota
	Ask
	Deny
)

func (d Decision) String() string { return [...]string{"allow", "ask", "deny"}[d] }

// Verdict is a decision with its reason.
type Verdict struct {
	Decision Decision
	Reason   string
}

// Rule matches actions: "bash(terraform plan*)", "edit(modules/**)",
// "web_fetch(registry.terraform.io)", "tf_plan" or "mcp__github__*".
type Rule struct {
	Raw     string
	Tool    string
	Pattern string
}

// ParseRule parses a rule string.
func ParseRule(s string) (Rule, error) {
	s = strings.TrimSpace(s)
	r := Rule{Raw: s}
	if s == "" {
		return r, fmt.Errorf("empty rule")
	}
	if i := strings.Index(s, "("); i >= 0 {
		if !strings.HasSuffix(s, ")") {
			return r, fmt.Errorf("rule %q: missing closing parenthesis", s)
		}
		r.Tool = strings.ToLower(strings.TrimSpace(s[:i]))
		r.Pattern = strings.TrimSpace(s[i+1 : len(s)-1])
	} else {
		r.Tool = strings.ToLower(s)
	}
	// Claude Code style capitalized names map to ours.
	switch r.Tool {
	case "bash", "shell":
		r.Tool = "bash"
	case "write", "multiedit", "multi_edit":
		r.Tool = "edit"
	case "webfetch":
		r.Tool = "web_fetch"
	}
	return r, nil
}

// toolGroups maps rule tool names to the tools they cover.
var toolGroups = map[string][]string{
	"edit": {"edit", "write", "hcl_edit"},
	"read": {"read"},
}

func (r Rule) coversTool(tool string) bool {
	if r.Tool == "*" || r.Tool == tool {
		return true
	}
	if group, ok := toolGroups[r.Tool]; ok {
		for _, t := range group {
			if t == tool {
				return true
			}
		}
	}
	if strings.HasSuffix(r.Tool, "*") && strings.HasPrefix(tool, strings.TrimSuffix(r.Tool, "*")) {
		return true
	}
	return false
}

// matchText matches a pattern with * wildcards against text.
func matchText(pattern, text string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	// Commands: "terraform plan*" also matches "terraform plan" exactly.
	if strings.HasSuffix(pattern, "*") && strings.TrimSuffix(pattern, "*") == text+" " {
		return true
	}
	ok, err := filepath.Match(escapeForMatch(pattern), escapeForMatch(text))
	if err == nil && ok {
		return true
	}
	// Fallback: simple prefix/suffix wildcard semantics across spaces and slashes.
	return wildcard(pattern, text)
}

func escapeForMatch(s string) string {
	return strings.NewReplacer("[", "\\[", "]", "\\]", "?", "\\?").Replace(s)
}

// wildcard implements * matching any run of characters, including / and space.
func wildcard(pattern, text string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == text
	}
	if !strings.HasPrefix(text, parts[0]) {
		return false
	}
	text = text[len(parts[0]):]
	for i := 1; i < len(parts)-1; i++ {
		idx := strings.Index(text, parts[i])
		if idx < 0 {
			return false
		}
		text = text[idx+len(parts[i]):]
	}
	return strings.HasSuffix(text, parts[len(parts)-1])
}

func (r Rule) matches(a tools.Action, root string) bool {
	if !r.coversTool(a.Tool) {
		return false
	}
	if r.Pattern == "" {
		return true
	}
	switch a.Tool {
	case "bash":
		// Every simple command must match; for a single command this is
		// the same as matching the whole line.
		if len(a.Parts) == 0 {
			return wildcard(r.Pattern, strings.TrimSpace(a.Target))
		}
		for _, p := range a.Parts {
			if !wildcard(r.Pattern, p) && !(strings.HasSuffix(r.Pattern, " *") && p == strings.TrimSuffix(r.Pattern, " *")) {
				return false
			}
		}
		return true
	case "edit", "write", "read", "hcl_edit":
		for _, p := range a.Paths {
			rel := p
			if root != "" {
				if rr, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(rr, "..") {
					rel = rr
				}
			}
			if ok, _ := doublestar.Match(r.Pattern, filepath.ToSlash(rel)); ok {
				return true
			}
			if ok, _ := doublestar.Match(r.Pattern, filepath.ToSlash(p)); ok {
				return true
			}
		}
		return len(a.Paths) == 0 && matchText(r.Pattern, a.Target)
	default:
		return matchText(r.Pattern, a.Target)
	}
}

// partMatches reports whether one part of a bash action matches the rule.
func (r Rule) partMatches(part string) bool {
	if r.Pattern == "" {
		return true
	}
	return wildcard(r.Pattern, part) || (strings.HasSuffix(r.Pattern, " *") && part == strings.TrimSuffix(r.Pattern, " *"))
}

// Config is the static input of an Engine.
type Config struct {
	Mode           Mode
	Allow          []string
	Ask            []string
	Deny           []string
	ProtectedPaths []string
	Root           string
}

// Engine evaluates actions. It is safe for concurrent use.
type Engine struct {
	mu        sync.RWMutex
	mode      Mode
	allow     []Rule
	ask       []Rule
	deny      []Rule
	session   []Rule
	protected []string
	root      string
}

// New creates an engine. Invalid rules are returned as an error.
func New(c Config) (*Engine, error) {
	e := &Engine{mode: c.Mode, protected: c.ProtectedPaths, root: c.Root}
	if e.mode == "" {
		e.mode = ModeDefault
	}
	parse := func(in []string) ([]Rule, error) {
		var out []Rule
		for _, s := range in {
			r, err := ParseRule(s)
			if err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, nil
	}
	var err error
	if e.allow, err = parse(c.Allow); err != nil {
		return nil, err
	}
	if e.ask, err = parse(c.Ask); err != nil {
		return nil, err
	}
	if e.deny, err = parse(c.Deny); err != nil {
		return nil, err
	}
	return e, nil
}

// Mode returns the current mode.
func (e *Engine) Mode() Mode {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.mode
}

// SetMode changes the mode.
func (e *Engine) SetMode(m Mode) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mode = m
}

// AllowForSession adds an allow rule that lasts until the session ends.
func (e *Engine) AllowForSession(rule string) error {
	r, err := ParseRule(rule)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.session = append(e.session, r)
	return nil
}

// IsProtected reports whether a path matches a protected pattern. On
// macOS and Windows file names are case-insensitive, so the match is too:
// TERRAFORM.TFSTATE is the same file there.
func (e *Engine) IsProtected(abs string) bool {
	slash := filepath.ToSlash(abs)
	fold := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	if fold {
		slash = strings.ToLower(slash)
	}
	for _, p := range e.protected {
		if fold {
			p = strings.ToLower(p)
		}
		if ok, _ := doublestar.Match(p, slash); ok {
			return true
		}
		if ok, _ := doublestar.Match(p, strings.TrimPrefix(slash, "/")); ok {
			return true
		}
	}
	return false
}

// Check decides on an action.
func (e *Engine) Check(a tools.Action) Verdict {
	e.mu.RLock()
	defer e.mu.RUnlock()

	if a.Risk == tools.RiskForbidden {
		return Verdict{Deny, "blocked: " + strings.Join(a.Reasons, "; ")}
	}
	// File tools never touch protected files. A shell command that names
	// one is found by a static check that can be wrong both ways (git rm
	// --cached terraform.tfstate is harmless), so it asks instead, in every
	// mode, and no allow rule lifts that.
	var sensitive []string
	for _, p := range a.Paths {
		if e.IsProtected(p) {
			if a.Tool == "bash" {
				sensitive = append(sensitive, p)
				continue
			}
			return Verdict{Deny, fmt.Sprintf("blocked: %s is protected (Terraform state and credentials contain secrets; use tf_state for read-only state inspection)", p)}
		}
	}
	for _, r := range e.deny {
		if e.denyMatches(r, a) {
			return Verdict{Deny, "denied by rule " + r.Raw}
		}
	}
	if e.mode == ModePlan && a.Risk != tools.RiskSafe && (a.Kind == tools.KindEdit || a.Kind == tools.KindExecute) {
		return Verdict{Deny, "plan mode is read-only: investigate, then present the plan and call exit_plan_mode"}
	}
	if len(sensitive) > 0 {
		return Verdict{Ask, "names protected files (" + strings.Join(sensitive, ", ") + "): state, credentials and keys contain secrets the model would see; use tf_state for state"}
	}
	if len(a.Sensitive) > 0 {
		return Verdict{Ask, strings.Join(a.Sensitive, "; ")}
	}
	if e.allowMatches(a) {
		return Verdict{Allow, "allowed by rule"}
	}
	for _, r := range e.ask {
		if r.matches(a, e.root) {
			return Verdict{Ask, "rule " + r.Raw}
		}
	}
	// Files outside the project are the user's other work: reaching them
	// needs approval in every mode, as reads outside the working directory
	// do in Claude Code. An allow rule (or "allow for this session") lifts it.
	if len(a.Outside) > 0 {
		return Verdict{Ask, "outside the project: " + strings.Join(a.Outside, ", ")}
	}
	if a.Risk == tools.RiskSafe {
		return Verdict{Allow, "read-only"}
	}
	if a.Risk == tools.RiskDangerous {
		return Verdict{Ask, strings.Join(a.Reasons, "; ")}
	}
	switch e.mode {
	case ModeAuto:
		return Verdict{Allow, "auto mode"}
	case ModeAcceptEdits:
		if a.Kind == tools.KindEdit {
			return Verdict{Allow, "accept-edits mode"}
		}
	}
	if a.Kind == tools.KindMeta {
		return Verdict{Allow, ""}
	}
	return Verdict{Ask, strings.Join(a.Reasons, "; ")}
}

// denyMatches: any part of a shell line matching a deny rule denies it.
func (e *Engine) denyMatches(r Rule, a tools.Action) bool {
	if a.Tool == "bash" && r.coversTool("bash") && len(a.Parts) > 0 {
		for _, p := range a.Parts {
			if r.partMatches(p) {
				return true
			}
		}
		return false
	}
	return r.matches(a, e.root)
}

// allowMatches: for shell lines, every part must be covered by some allow
// rule or be read-only on its own.
func (e *Engine) allowMatches(a tools.Action) bool {
	rules := append(append([]Rule(nil), e.allow...), e.session...)
	if len(rules) == 0 {
		return false
	}
	// Read-only parts need no rule, unless the command reaches outside the
	// project: then a rule must match the whole command.
	if a.Tool == "bash" && len(a.Parts) > 1 && len(a.Outside) == 0 {
		for i, p := range a.Parts {
			if i < len(a.PartRisks) && a.PartRisks[i] == tools.RiskSafe {
				continue
			}
			covered := false
			for _, r := range rules {
				if r.coversTool("bash") && r.partMatches(p) {
					covered = true
					break
				}
			}
			if !covered {
				return false
			}
		}
		return true
	}
	for _, r := range rules {
		if r.matches(a, e.root) {
			return true
		}
	}
	return false
}
