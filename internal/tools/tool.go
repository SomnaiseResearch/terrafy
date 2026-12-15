// Package tools defines the tool interface the agent exposes to models and
// the built-in general-purpose tools (files, search, shell, todos).
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// Kind classifies what a tool does, for permissions and scheduling.
type Kind int

const (
	// KindRead only reads the workspace or tool state.
	KindRead Kind = iota
	// KindEdit changes files in the workspace.
	KindEdit
	// KindExecute runs programs.
	KindExecute
	// KindNetwork talks to services outside the machine.
	KindNetwork
	// KindMeta changes agent state only (todos, questions, skills).
	KindMeta
)

func (k Kind) String() string {
	switch k {
	case KindRead:
		return "read"
	case KindEdit:
		return "edit"
	case KindExecute:
		return "execute"
	case KindNetwork:
		return "network"
	default:
		return "meta"
	}
}

// Risk grades a concrete action.
type Risk int

const (
	RiskSafe Risk = iota
	RiskNormal
	RiskDangerous
	RiskForbidden
)

func (r Risk) String() string {
	switch r {
	case RiskSafe:
		return "safe"
	case RiskNormal:
		return "normal"
	case RiskDangerous:
		return "dangerous"
	default:
		return "forbidden"
	}
}

// Action describes what a tool call would do. The permission engine decides
// on it and the UI shows it when it asks the user.
type Action struct {
	Tool    string
	Kind    Kind
	Risk    Risk
	Summary string
	// Target is what permission rules match against: a command for bash, a
	// path for file tools, a domain for network tools.
	Target string
	// Paths lists files the action reads or writes (absolute).
	Paths []string
	// Outside is set when the action reaches files outside the project
	// (and outside Terrafy's own work directories). It always needs the
	// user's approval or an allow rule, in every permission mode.
	Outside []string
	// Sensitive names secrets the action would print (a shell command that
	// shows state or sensitive outputs). It always needs the user's
	// approval, in every mode; allow rules do not lift it.
	Sensitive []string
	// Parts lists the simple commands of a shell line; allow rules must
	// match every part, deny rules any part.
	Parts []string
	// PartRisks holds the risk of each part; read-only parts need no rule.
	PartRisks []Risk
	Preview   string
	Reasons   []string
	// RuleHint is the rule that "always allow" would add, e.g. "bash(terraform plan*)".
	RuleHint string
}

// Tool is something the model can call.
type Tool interface {
	Name() string
	Description() string
	Schema() json.RawMessage
	Kind() Kind
	// Describe turns an input into an Action for the permission check.
	Describe(env *Env, input json.RawMessage) (Action, error)
	Run(ctx context.Context, env *Env, input json.RawMessage) *Result
}

// ParallelSafe is implemented by tools whose calls may run concurrently.
type ParallelSafe interface {
	ParallelSafe() bool
}

// Result is the outcome of a tool call.
type Result struct {
	// Content goes back to the model.
	Content string
	IsError bool
	// Summary is a one-line description for the UI.
	Summary string
	// Display carries structured data for rich rendering.
	Display any
	// Changed lists files the call modified.
	Changed []string
	// Images go to the model after the tool results, for a model that
	// reads images (the read tool on a diagram, for example).
	Images []llm.Part
}

// Errorf builds an error result.
func Errorf(format string, args ...any) *Result {
	msg := fmt.Sprintf(format, args...)
	return &Result{Content: msg, IsError: true, Summary: msg}
}

// Registry holds the tools of a session.
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

// NewRegistry creates a registry with the given tools.
func NewRegistry(ts ...Tool) *Registry {
	r := &Registry{tools: map[string]Tool{}}
	for _, t := range ts {
		r.Add(t)
	}
	return r
}

// Add registers or replaces a tool.
func (r *Registry) Add(t Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools[t.Name()] = t
}

// Remove unregisters a tool.
func (r *Registry) Remove(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tools, name)
}

// Get returns a tool by name.
func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

// All returns the tools sorted by name, so the tool list (and with it the
// provider prompt cache) is deterministic.
func (r *Registry) All() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Tool, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// Specs returns the model-facing tool specifications, optionally filtered.
func (r *Registry) Specs(filter func(Tool) bool) []llm.ToolSpec {
	var specs []llm.ToolSpec
	for _, t := range r.All() {
		if filter != nil && !filter(t) {
			continue
		}
		specs = append(specs, llm.ToolSpec{Name: t.Name(), Description: t.Description(), Schema: t.Schema()})
	}
	return specs
}

// Decode unmarshals a tool input strictly enough to catch truncated or
// malformed JSON before a tool runs.
func Decode(input json.RawMessage, v any) error {
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	if !json.Valid(input) {
		return fmt.Errorf("INVALID_JSON: the tool input is not valid JSON: %s", truncate(string(input), 300))
	}
	if err := json.Unmarshal(input, v); err != nil {
		return fmt.Errorf("invalid input: %v", err)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
