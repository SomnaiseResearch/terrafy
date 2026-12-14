package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/agent"
	"github.com/SomnaiseResearch/terra/internal/llm"
	"github.com/SomnaiseResearch/terra/internal/tools"
)

// TaskTool runs a sub-agent with a fresh context for a self-contained
// subtask and returns its report. Sub-agents are read-only: they can read,
// search, look up schemas and docs, validate and scan, but not edit.
type TaskTool struct{ App *App }

func (TaskTool) Name() string { return "task" }
func (TaskTool) Description() string {
	return "Delegate a self-contained subtask to a sub-agent with its own fresh context, so your context stays small. " +
		"type=explore investigates (finds and reads modules, searches code, looks up schemas and docs) and reports findings with paths. " +
		"type=review independently reviews changes for correctness, security and blast radius (it may validate and scan). " +
		"Sub-agents cannot edit files. Give a complete prompt: they do not see this conversation. Several tasks can run in parallel."
}
func (TaskTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"description":{"type":"string","description":"Three to six words for the UI"},
"prompt":{"type":"string","description":"The full task with all context the sub-agent needs"},
"type":{"type":"string","enum":["explore","review"]}},
"required":["description","prompt"],"additionalProperties":false}`)
}
func (TaskTool) Kind() tools.Kind   { return tools.KindMeta }
func (TaskTool) ParallelSafe() bool { return true }

type taskInput struct {
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	Type        string `json:"type"`
}

func (t TaskTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in taskInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	return tools.Action{Tool: "task", Kind: tools.KindMeta, Risk: tools.RiskSafe, Summary: in.Description}, nil
}

// subagentTools are the tools a read-only sub-agent may use.
var subagentTools = map[string]bool{
	"read": true, "glob": true, "grep": true, "ls": true, "web_fetch": true, "web_search": true,
	"tf_map": true, "tf_schema": true, "tf_docs": true, "tf_registry": true, "skill": true,
	"tf_validate": true, "scan": true, "tf_check": true, "tf_state": true, "cloud_context": true,
}

const subagentPrompt = `# Sub-agent
You are a sub-agent of %s working on one delegated task with a fresh context. You cannot edit files and you cannot ask the user questions. Work efficiently, then end with a concise report: what you found, with file paths and line numbers, resource addresses and concrete recommendations. Say clearly what you could not verify.`

func (t TaskTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in taskInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return tools.Errorf("prompt is empty")
	}
	a := t.App
	sys := append([]llm.SystemBlock(nil), a.Agent.System()...)
	sys = append(sys, llm.SystemBlock{Text: fmt.Sprintf(subagentPrompt, "Terrafy")})
	if in.Type == "review" {
		sys = append(sys, llm.SystemBlock{Text: "Review like a strict senior infrastructure engineer: check the changes against the request, look for broken references, wrong arguments, unintended destroys or replacements, security regressions and missing validation. Run tf_validate and scan on the touched modules."})
	}
	progress := env.Emit
	callID := env.CallID
	// The sub-agent gets its own registry: the shared tools it may use plus
	// its own context tool (the parent's must keep pointing at the parent).
	reg := tools.NewRegistry()
	for _, tl := range a.Tools.All() {
		if subagentTools[tl.Name()] {
			reg.Add(tl)
		}
	}
	// Exploration may run on the configured small model; reviews always
	// use the main model.
	provider, model := a.Provider, a.Model
	if in.Type != "review" && a.Cfg.SmallModel != "" {
		if p, info, _, err := a.ResolveModel(a.Cfg.SmallModel); err == nil {
			provider, model = p, info
		}
	}
	sub := agent.New(agent.Options{
		Provider:        provider,
		Model:           model,
		Tools:           reg,
		Perms:           a.Perms,
		Approver:        a.Agent.Approver(),
		Env:             a.Agent.Env(),
		System:          sys,
		Effort:          a.Agent.Effort(),
		MaxTurns:        60,
		MaxOutputTokens: a.Cfg.MaxOutputTokens,
		ContextMode:     agent.ContextSelf,
	}, func(ev agent.Event) {
		if progress == nil {
			return
		}
		switch ev.Kind {
		case agent.EvToolStart:
			label := ev.ToolName
			if ev.Action != nil && ev.Action.Summary != "" {
				label += " " + ev.Action.Summary
			}
			progress(tools.Progress{CallID: callID, Text: "↳ " + label + "\n"})
		}
	})
	reg.Add(sub.ContextTool())
	if err := sub.Run(ctx, in.Prompt); err != nil {
		return tools.Errorf("sub-agent failed: %v", err)
	}
	report := ""
	for _, m := range sub.History() {
		if m.Role == llm.RoleAssistant {
			if txt := strings.TrimSpace(m.Text()); txt != "" {
				report = txt
			}
		}
	}
	if report == "" {
		report = "(the sub-agent returned no report)"
	}
	usage, cost, _ := sub.Usage()
	summary := fmt.Sprintf("%s done (%d tokens in, %d out)", in.Description, usage.InputTokens+usage.CacheReadTokens, usage.OutputTokens)
	_ = cost
	return &tools.Result{Content: env.Limit(report), Summary: summary}
}
