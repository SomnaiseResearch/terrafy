package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// Tool modes: which tools the model is offered.
const (
	// ToolsAuto offers the core tools when the model's context window is
	// small, every tool otherwise.
	ToolsAuto = "auto"
	ToolsAll  = "all"
	ToolsCore = "core"
)

// smallContext is the context window below which ToolsAuto offers only
// the core tools: the schemas of every tool take about 9,000 tokens.
const smallContext = 48_000

// coreTools are offered in every mode: reading, editing, the shell and
// the Terraform checks a turn needs. tool_search loads the others.
var coreTools = map[string]bool{
	"read": true, "write": true, "edit": true, "ls": true, "glob": true, "grep": true,
	"bash": true, "shell_output": true, "kill_shell": true, "todo_write": true, "ask_user": true,
	"memory": true, "skill": true, "context": true,
	"tf_map": true, "tf_schema": true, "tf_validate": true, "tf_plan": true, "tf_check": true,
	"tf_init": true, "tf_fmt": true, "tf_state": true,
}

// compactTools reports whether only the core tools are offered. Call
// with a.mu held.
func (a *Agent) compactTools() bool {
	switch a.opts.ToolMode {
	case ToolsCore:
		return true
	case ToolsAll:
		return false
	}
	w := a.opts.Model.ContextWindow
	return w > 0 && w < smallContext
}

// offered is the filter of the tools the model sees. Call with a.mu held.
func (a *Agent) offered() func(tools.Tool) bool {
	base := a.opts.ToolFilter
	compact := a.compactTools()
	loaded := make(map[string]bool, len(a.loadedTools))
	for k := range a.loadedTools {
		loaded[k] = true
	}
	return func(t tools.Tool) bool {
		if base != nil && !base(t) {
			return false
		}
		n := t.Name()
		if n == "tool_search" {
			return compact
		}
		return !compact || coreTools[n] || loaded[n]
	}
}

// offeredNow is offered for callers that do not hold a.mu.
func (a *Agent) offeredNow() func(tools.Tool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.offered()
}

// loadTool offers a tool from the next request on: tool_search found it,
// or the model called it by the name the instructions gave.
func (a *Agent) loadTool(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.loadedTools == nil {
		a.loadedTools = map[string]bool{}
	}
	a.loadedTools[name] = true
}

// ToolSearchTool finds and loads tools that are not offered.
func (a *Agent) ToolSearchTool() tools.Tool { return ToolSearchTool{agent: a} }

// ToolSearchTool is the tool_search tool.
type ToolSearchTool struct{ agent *Agent }

func (ToolSearchTool) Name() string { return "tool_search" }
func (ToolSearchTool) Description() string {
	return "Find and load tools that are not offered yet. To leave room in the model's small context, only the core tools are " +
		"loaded (reading, editing, the shell, schema, validate, plan, check, state). query names what you need in a few words " +
		"(\"virtual plan refactor\", \"sandbox deploy\", \"expression\", \"import\", \"pin module\"), or * for the list of all; the " +
		"best matches are loaded and offered from your next step on."
}
func (ToolSearchTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`)
}
func (ToolSearchTool) Kind() tools.Kind { return tools.KindRead }
func (t ToolSearchTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	return tools.Action{Tool: "tool_search", Kind: tools.KindRead, Risk: tools.RiskNormal, Summary: "Find tools", RuleHint: "tool_search"}, nil
}

func (t ToolSearchTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Query string `json:"query"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	a := t.agent
	a.mu.Lock()
	reg := a.opts.Tools
	visible := a.offered()
	a.mu.Unlock()
	type hit struct {
		name, desc string
		score      int
	}
	var hits []hit
	words := strings.Fields(strings.ToLower(in.Query))
	for _, tl := range reg.All() {
		name := tl.Name()
		if name == "tool_search" || visible(tl) {
			continue
		}
		desc := tl.Description()
		score := 0
		if in.Query == "*" {
			score = 1
		}
		hay := strings.ToLower(name + " " + desc)
		for _, w := range words {
			switch {
			case strings.Contains(strings.ToLower(name), w):
				score += 3
			case strings.Contains(hay, w):
				score++
			}
		}
		if score > 0 {
			hits = append(hits, hit{name, firstSentence(desc), score})
		}
	}
	if len(hits) == 0 {
		return &tools.Result{Content: "No tool that is not loaded yet matches; try other words or *.", Summary: "no match"}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].name < hits[j].name
	})
	var b strings.Builder
	if in.Query == "*" {
		b.WriteString("Tools that are not loaded (load one by searching for its name):\n")
		for _, h := range hits {
			fmt.Fprintf(&b, "- %s: %s\n", h.name, h.desc)
		}
		return &tools.Result{Content: strings.TrimRight(b.String(), "\n"), Summary: fmt.Sprintf("%d tools", len(hits))}
	}
	if len(hits) > 4 {
		hits = hits[:4]
	}
	b.WriteString("Loaded, offered from your next step on:\n")
	for _, h := range hits {
		a.loadTool(h.name)
		fmt.Fprintf(&b, "- %s: %s\n", h.name, h.desc)
	}
	return &tools.Result{Content: strings.TrimRight(b.String(), "\n"), Summary: fmt.Sprintf("loaded %d", len(hits))}
}

func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i > 0 {
		return s[:i+1]
	}
	return s
}
