package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TaskTool runs a sub-agent with a fresh context for a self-contained
// subtask and returns its report. explore and review sub-agents are
// read-only; implement sub-agents may write, but only inside their scope
// directory, and their changes pass the quality gate.
type TaskTool struct{ App *App }

func (TaskTool) Name() string { return "task" }
func (TaskTool) Description() string {
	return "Delegate a self-contained subtask to a sub-agent with its own fresh context, so your context stays small. " +
		"type=explore investigates (finds and reads modules, searches code, looks up schemas and docs) and reports findings with paths. " +
		"type=review independently reviews changes for correctness, security and blast radius (it may validate and scan). " +
		"type=implement builds or changes code, but only inside scope (a directory such as modules/network); its changes pass the " +
		"quality gate. Use it to work on independent modules in parallel. Explore and review cannot edit. Give a complete prompt: " +
		"sub-agents do not see this conversation. Several tasks can run in parallel."
}
func (TaskTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"description":{"type":"string","description":"Three to six words for the UI"},
"prompt":{"type":"string","description":"The full task with all context the sub-agent needs"},
"type":{"type":"string","enum":["explore","review","implement"]},
"scope":{"type":"string","description":"implement: the only directory the sub-agent may change"}},
"required":["description","prompt"],"additionalProperties":false}`)
}
func (TaskTool) Kind() tools.Kind   { return tools.KindMeta }
func (TaskTool) ParallelSafe() bool { return true }

type taskInput struct {
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	Type        string `json:"type"`
	Scope       string `json:"scope"`
}

func (t TaskTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in taskInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	if in.Type == "implement" {
		if strings.TrimSpace(in.Scope) == "" {
			return tools.Action{}, fmt.Errorf("implement needs scope: the directory the sub-agent may change")
		}
		abs, inside := env.Resolve(in.Scope)
		if !inside {
			return tools.Action{}, fmt.Errorf("scope %s is outside the project", in.Scope)
		}
		return tools.Action{Tool: "task", Kind: tools.KindEdit, Risk: tools.RiskNormal, Summary: in.Description + " in " + env.Rel(abs),
			Target: env.Rel(abs), RuleHint: "task(implement)", Reasons: []string{"a sub-agent writes files in " + env.Rel(abs)}}, nil
	}
	return tools.Action{Tool: "task", Kind: tools.KindMeta, Risk: tools.RiskSafe, Summary: in.Description}, nil
}

// writeTools are added for implement sub-agents, limited to their scope.
var writeTools = map[string]bool{"write": true, "edit": true, "tf_fmt": true, "tf_init": true}

// scopedTool refuses file changes outside a directory.
type scopedTool struct {
	tools.Tool
	scope string
}

func (s scopedTool) check(env *tools.Env, input json.RawMessage) error {
	var in struct {
		Path string `json:"path"`
		Dir  string `json:"dir"`
	}
	_ = json.Unmarshal(input, &in)
	target := in.Path
	if target == "" {
		target = in.Dir
	}
	if target == "" {
		target = "."
	}
	abs, inside := env.Resolve(target)
	if !inside {
		return fmt.Errorf("%s is outside the project", target)
	}
	rel, err := filepath.Rel(s.scope, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("this sub-agent may only change files in %s, not %s", env.Rel(s.scope), env.Rel(abs))
	}
	return nil
}

func (s scopedTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	if err := s.check(env, input); err != nil {
		return tools.Action{}, err
	}
	return s.Tool.Describe(env, input)
}

func (s scopedTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	if err := s.check(env, input); err != nil {
		return tools.Errorf("%v", err)
	}
	return s.Tool.Run(ctx, env, input)
}

// subagentTools are the tools a read-only sub-agent may use.
var subagentTools = map[string]bool{
	"read": true, "glob": true, "grep": true, "ls": true, "web_fetch": true, "web_search": true,
	"tf_map": true, "tf_schema": true, "tf_docs": true, "tf_registry": true, "skill": true,
	"tf_validate": true, "scan": true, "tf_check": true, "tf_state": true, "cloud_context": true,
	"tf_eval": true, "tf_query": true, "tf_module_upgrade": true, "tf_envs": true,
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
	var scope string
	if in.Type == "implement" {
		abs, inside := env.Resolve(in.Scope)
		if !inside {
			return tools.Errorf("scope %s is outside the project", in.Scope)
		}
		scope = abs
		sys = append(sys, llm.SystemBlock{Text: "You implement this task yourself. You may create and edit files only in " + env.Rel(abs) +
			". Follow the project's conventions, ground every resource in tf_schema, and finish with a report of the files you changed and what you verified."})
	}
	progress := env.Emit
	callID := env.CallID
	// The sub-agent gets its own registry: the shared tools it may use plus
	// its own context tool (the parent's must keep pointing at the parent).
	reg := tools.NewRegistry()
	for _, tl := range a.Tools.All() {
		switch {
		case subagentTools[tl.Name()]:
			reg.Add(tl)
		case scope != "" && writeTools[tl.Name()]:
			reg.Add(scopedTool{Tool: tl, scope: scope})
		}
	}
	// Exploration may run on the configured small model; reviews always
	// use the main model.
	provider, model := a.Provider, a.Model
	if in.Type == "explore" && a.Cfg.SmallModel != "" {
		if p, info, _, err := a.ResolveModel(a.Cfg.SmallModel); err == nil {
			provider, model = p, info
		}
	}
	sub := agent.New(agent.Options{
		Provider:        provider,
		Model:           model,
		Tools:           reg,
		Perms:           a.Perms,
		Hooks:           a.agentHooks(),
		Approver:        a.Agent.Approver(),
		Env:             a.Agent.Env(),
		System:          sys,
		Effort:          a.Agent.Effort(),
		MaxTurns:        80,
		MaxOutputTokens: a.Cfg.MaxOutputTokens,
		ContextMode:     agent.ContextSelf,
		Gate:            gateIf(scope != "", a),
		GateRounds:      a.Cfg.Gate.MaxRounds,
		Nested:          true,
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
	if scope != "" {
		if changed := sub.Changed(); len(changed) > 0 {
			report += "\n\nFiles changed by the sub-agent: " + strings.Join(changed, ", ")
		}
	}
	usage, cost, _ := sub.Usage()
	summary := fmt.Sprintf("%s done (%d tokens in, %d out)", in.Description, usage.InputTokens+usage.CacheReadTokens, usage.OutputTokens)
	_ = cost
	return &tools.Result{Content: env.Limit(report), Summary: summary}
}

// gateIf returns the session's quality gate for writing sub-agents.
func gateIf(on bool, a *App) agent.Gate {
	if !on {
		return nil
	}
	return a.GateFor()
}
