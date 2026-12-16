// Package app wires configuration, model provider, tools, permissions,
// hooks and the agent into one session.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/commands"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/guard"
	"github.com/SomnaiseResearch/terrafy/internal/hooks"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/llm/providers"
	"github.com/SomnaiseResearch/terrafy/internal/permission"
	"github.com/SomnaiseResearch/terrafy/internal/secrets"
	"github.com/SomnaiseResearch/terrafy/internal/session"
	"github.com/SomnaiseResearch/terrafy/internal/shellsafe"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// Options are the command-line choices for a session.
type Options struct {
	Cwd                string
	Model              string
	Effort             string
	Mode               string
	Trust              bool
	Continue           bool
	Resume             string
	AppendSystemPrompt string
	MaxTurns           int
	// ContextMode overrides context.management.
	ContextMode string
	// Target overrides the deployment target: sandbox, cloud or none.
	Target string
	// Interactive is true for the TUI (enables the ask_user tool).
	Interactive bool
	// ExtraEnv is added to the environment of every command the agent's
	// tools run (shell, Terraform, cloud CLIs), for example to point them at
	// a local cloud emulator in evaluations.
	ExtraEnv []string
	// Bare runs a general coding agent without the Terraform engine,
	// skills, quality gate and Terraform prompt (the evaluation baseline).
	Bare bool
}

// Facts are discovered once per session.
type Facts struct {
	Terraform *terraform.Binary
	GitBranch string
	Scanners  []string
}

// App is one running session.
type App struct {
	Opts     Options
	Loaded   *config.Result
	Cfg      *config.Config
	Home     string
	Root     string
	WorkDir  string
	Trusted  bool
	ModelKey string
	Model    llm.ModelInfo
	Provider llm.Provider
	Perms    *permission.Engine
	Tools    *tools.Registry
	Env      *tools.Env
	Agent    *agent.Agent
	Session  *session.Session
	Hooks    *hooks.Runner
	Facts    Facts
	Started  time.Time
	// Commands are the custom slash commands.
	Commands []commands.Command

	extensions []Extension
	resumed    []llm.Message
	guard      *guard.Server
	gateImpl   agent.Gate
}

// Extension adds tools or prompt sections to a session (Terraform engine,
// skills, MCP servers, sandbox, cloud context). Extensions are registered
// by their packages in init functions.
type Extension interface {
	Name() string
	// Setup runs before the agent is created.
	Setup(ctx context.Context, a *App, in *agent.PromptInput) error
	// Close releases resources at the end of the session.
	Close() error
}

var registry []func() Extension

// Register adds an extension constructor.
func Register(fn func() Extension) { registry = append(registry, fn) }

// New builds a session.
func New(ctx context.Context, o Options, emit func(agent.Event)) (*App, error) {
	cwd := o.Cwd
	if cwd == "" {
		var err error
		if cwd, err = os.Getwd(); err != nil {
			return nil, err
		}
	}
	cwd, _ = filepath.Abs(cwd)
	loaded, err := config.Load(config.Options{Cwd: cwd, TrustProject: o.Trust})
	if err != nil {
		return nil, err
	}
	cfg := loaded.Config
	a := &App{
		Opts:    o,
		Loaded:  loaded,
		Cfg:     cfg,
		Home:    loaded.HomeDir,
		Root:    loaded.ProjectRoot,
		WorkDir: cwd,
		Trusted: o.Trust || config.IsTrusted(loaded.HomeDir, loaded.ProjectRoot),
		Started: time.Now(),
	}
	a.Commands, _ = commands.Load(a.Home, a.Root, a.Trusted)
	if o.Effort != "" {
		cfg.Effort = o.Effort
	}
	if o.MaxTurns > 0 {
		cfg.MaxTurns = o.MaxTurns
	}
	if o.ContextMode != "" {
		cfg.Context.Management = o.ContextMode
	}
	if o.Target != "" {
		cfg.Target = o.Target
	}
	if err := ValidTarget(cfg.Target); err != nil {
		return nil, err
	}

	// Model and provider.
	// Models listed in earlier runs: their context windows and prices.
	providers.LoadModelCache(a.Home)
	modelKey := o.Model
	if modelKey == "" {
		modelKey = cfg.Model
	}
	if modelKey == "" {
		// No default model: the user chooses (the interface asks first).
		return nil, providers.NoModelError(ctx, cfg)
	}
	if err := a.SetModel(modelKey); err != nil {
		return nil, err
	}

	// Permissions.
	modeName := cfg.Permissions.Mode
	if o.Mode != "" {
		modeName = o.Mode
	}
	mode, err := permission.ParseMode(modeName)
	if err != nil {
		return nil, err
	}
	a.Perms, err = permission.New(permission.Config{
		Mode:           mode,
		Allow:          cfg.Permissions.Allow,
		Ask:            cfg.Permissions.Ask,
		Deny:           cfg.Permissions.Deny,
		ProtectedPaths: cfg.Permissions.ProtectedPaths,
		Root:           a.Root,
	})
	if err != nil {
		return nil, fmt.Errorf("permissions: %w", err)
	}

	// Facts.
	// The Terraform the project asks for (.terraform-version,
	// required_version): installed when the one on this machine does not
	// fit, or there is none.
	bin, note, berr := terraform.ResolveBinary(ctx, cfg.Terraform.Binary, cfg.Terraform.Install, a.Root, filepath.Join(a.Home, "cache", "terraform"))
	a.Facts.Terraform = bin
	switch {
	case berr != nil && bin != nil:
		emitNotice(emit, "Terraform: "+berr.Error())
	case note != "":
		emitNotice(emit, note)
	}
	a.Facts.GitBranch = gitBranch(a.Root)

	// Tool environment and base tools.
	extraEnv := []string{}
	if dir := pluginCacheDir(cfg, a.Home); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		extraEnv = append(extraEnv, "TF_PLUGIN_CACHE_DIR="+dir)
	}
	a.Env = &tools.Env{
		Root:        a.Root,
		WorkDir:     cwd,
		Files:       tools.NewFileTracker(),
		Checkpoints: tools.NewCheckpoints(),
		Todos:       &tools.TodoList{},
		ExtraEnv:    append(extraEnv, o.ExtraEnv...),
		OutputLimit: cfg.Context.ToolOutputLimit,
		Redact:      secrets.Redact,
		// Terrafy's own work directories: saved plans and sandbox copies
		// that tool results point to.
		Allowed: []string{filepath.Join(a.Home, "plans"), filepath.Join(a.Home, "sandbox")},
	}
	a.Env.Shells = tools.NewShells()
	a.Env.Shells.OnExit = func(sh *tools.Shell) {
		label := sh.Description
		if label == "" {
			label = sh.Command
		}
		if r := []rune(label); len(r) > 60 {
			label = string(r[:59]) + "…"
		}
		msg := fmt.Sprintf("Background shell %s (%s) %s.", sh.ID, label, sh.Status())
		if a.Agent != nil {
			a.Agent.Remind(msg + " Read the rest of its output with shell_output.")
			a.Agent.Notice(msg)
		}
	}
	if a.Perms != nil {
		// Searches skip protected files and files a deny rule keeps from
		// being read.
		perms := a.Perms
		a.Env.Protected = func(abs string) bool { return perms.IsProtected(abs) || perms.DeniesRead(abs) }
	}
	if cfg.Permissions.TerraformGuard != "off" && guard.Supported() {
		if g, err := guard.Start(filepath.Join(a.Home, "run"), a.guardDecide); err == nil {
			a.guard = g
			a.Env.ShellEnv = g.Env(os.Getenv("PATH"))
		} else {
			emitNotice(emit, "terraform guard unavailable: "+err.Error())
		}
	}
	if cfg.Permissions.ShellSandbox != "off" {
		a.Env.Sandbox = tools.NewShellSandbox(cfg.Permissions.ProtectedPaths)
	}
	a.Tools = tools.NewRegistry(
		tools.ReadTool{}, tools.WriteTool{}, tools.EditTool{},
		tools.GlobTool{}, tools.GrepTool{}, tools.LsTool{},
		tools.BashTool{AllowApply: cfg.Target == "cloud"},
		tools.ShellOutputTool{}, tools.KillShellTool{},
		tools.TodoTool{},
		tools.GitHubTool{},
		tools.MemoryTool{Home: a.Home},
	)
	a.RefreshWebTools()
	if o.Interactive {
		a.Tools.Add(tools.AskTool{})
	}

	// Session.
	if err := a.openSession(o); err != nil {
		return nil, err
	}

	// Hooks only from trusted configuration (project hooks are dropped by
	// the loader when the project is not trusted).
	a.Hooks = hooks.New(cfg.Hooks, a.Session.ID, a.Session.Path, a.Root, func() string { return string(a.Perms.Mode()) })

	// Prompt input and extensions.
	in := &agent.PromptInput{
		Root:               a.Root,
		WorkDir:            cwd,
		Date:               time.Now(),
		GitBranch:          a.Facts.GitBranch,
		Extra:              o.AppendSystemPrompt,
		Trusted:            a.Trusted,
		SelfManagedContext: contextMode(cfg) == agent.ContextSelf,
		Target:             cfg.Target,
	}
	if a.Facts.Terraform != nil {
		in.TerraformBinary = a.Facts.Terraform.Name
		in.TerraformVersion = a.Facts.Terraform.Version
	}
	in.ProjectDocs = readProjectDocs(a.Root, cfg.Context.ProjectFiles, a.Perms.IsProtected)
	in.Memory = readMemory(a.Root, a.Home)
	for _, fn := range registry {
		if o.Bare {
			break
		}
		ext := fn()
		if err := ext.Setup(ctx, a, in); err != nil {
			emitNotice(emit, fmt.Sprintf("%s: %v", ext.Name(), err))
		}
		// Registered even after an error: a partial setup (some MCP servers
		// connected) holds sessions that Close must end.
		a.extensions = append(a.extensions, ext)
	}
	in.Scanners = a.Facts.Scanners

	var hk agent.Hooks
	if a.Hooks != nil {
		hk = a.Hooks
	}
	var goalProvider llm.Provider
	var goalModel llm.ModelInfo
	if cfg.GoalModel != "" {
		if p, info, _, err := a.ResolveModel(cfg.GoalModel); err == nil {
			goalProvider, goalModel = p, info
		} else {
			emitNotice(emit, "goal_model: "+err.Error()+"; the main model checks goals")
		}
	}
	a.Agent = agent.New(agent.Options{
		Provider:        a.Provider,
		Model:           a.Model,
		GoalProvider:    goalProvider,
		GoalModel:       goalModel,
		Tools:           a.Tools,
		Perms:           a.Perms,
		Hooks:           hk,
		Gate:            a.gate(),
		Recorder:        a.Session,
		Env:             a.Env,
		System:          systemFor(o, in),
		Effort:          cfg.Effort,
		ShowThinking:    cfg.UI.ShowThinking,
		MaxTurns:        cfg.MaxTurns,
		MaxOutputTokens: cfg.MaxOutputTokens,
		CompactAt:       cfg.Context.CompactAt,
		GateRounds:      cfg.Gate.MaxRounds,
		SessionID:       a.Session.ID,
		ContextMode:     contextMode(cfg),
		ToolMode:        cfg.Context.Tools,
	}, emit)
	if contextMode(cfg) == agent.ContextSelf {
		a.Tools.Add(a.Agent.ContextTool())
	}
	// Offered only when the model's context is small (see context.tools).
	a.Tools.Add(a.Agent.ToolSearchTool())
	if !o.Bare {
		a.Tools.Add(TaskTool{App: a})
	}
	if a.resumed != nil {
		a.Agent.SetHistory(a.resumed)
		a.Agent.SetArchive(session.ReplayArchive(a.Session.Path))
	}
	if a.Hooks != nil {
		hr := a.Hooks.SessionStart(ctx, a.sessionSource())
		for _, m := range hr.Messages {
			emitNotice(emit, m)
		}
		// What a session start hook prints is context for the model, as
		// in Claude Code.
		if strings.TrimSpace(hr.Context) != "" {
			a.Agent.Remind("<session-start-hook>\n" + hr.Context + "\n</session-start-hook>")
		}
	}
	return a, nil
}

// agentHooks returns the hooks for an agent, or nil (a nil *hooks.Runner
// in the interface would not compare equal to nil).
func (a *App) agentHooks() agent.Hooks {
	if a.Hooks == nil {
		return nil
	}
	return a.Hooks
}

func systemFor(o Options, in *agent.PromptInput) []llm.SystemBlock {
	if o.Bare {
		return agent.GenericSystem(*in)
	}
	return agent.BuildSystem(*in)
}

func contextMode(cfg *config.Config) string {
	switch cfg.Context.Management {
	case agent.ContextAuto, agent.ContextOff, agent.ContextSelf:
		return cfg.Context.Management
	}
	return agent.ContextSelf
}

func emitNotice(emit func(agent.Event), text string) {
	if emit != nil {
		emit(agent.Event{Kind: agent.EvNotice, Level: agent.LevelWarn, Text: text})
	}
}

// ResolveModel builds the provider and model metadata for "provider/model".
func (a *App) ResolveModel(key string) (llm.Provider, llm.ModelInfo, string, error) {
	provID, modelID := llm.SplitModel(key)
	if provID == "" {
		return nil, llm.ModelInfo{}, "", fmt.Errorf("model %q: write it as provider/model, e.g. anthropic/claude-opus-5-5 or deepseek/deepseek-flash", key)
	}
	if modelID == "" {
		if p, ok := llm.Presets[provID]; ok && p.DefaultModel != "" {
			modelID = p.DefaultModel
		} else {
			return nil, llm.ModelInfo{}, "", fmt.Errorf("model %q: name the model too, as %s/<model>; terrafy models %s lists them", key, provID, provID)
		}
	}
	prov, err := providers.Build(a.Cfg, provID)
	if err != nil {
		return nil, llm.ModelInfo{}, "", err
	}
	info := llm.LookupModel(provID, modelID)
	if ov, ok := a.Cfg.Models[provID+"/"+modelID]; ok {
		applyOverride(&info, ov)
	}
	return prov, info, provID + "/" + modelID, nil
}

// SetModel switches to "provider/model".
func (a *App) SetModel(key string) error {
	prov, info, full, err := a.ResolveModel(key)
	if err != nil {
		return err
	}
	a.Provider, a.Model, a.ModelKey = prov, info, full
	if a.Agent != nil {
		a.Agent.SetModel(prov, info)
	}
	return nil
}

func applyOverride(m *llm.ModelInfo, o config.ModelOverride) {
	if o.ContextWindow > 0 {
		m.ContextWindow = o.ContextWindow
	}
	if o.MaxOutput > 0 {
		m.MaxOutput = o.MaxOutput
	}
	if o.InputPrice > 0 || o.OutputPrice > 0 {
		m.InputPrice, m.OutputPrice = o.InputPrice, o.OutputPrice
		m.CacheReadPrice, m.CacheWritePrice = o.CacheReadPrice, o.CacheWritePrice
		m.PriceKnown = true
	}
	if o.Reasoning != nil {
		m.Reasoning = *o.Reasoning
	}
}

func (a *App) sessionSource() string {
	if a.Opts.Continue || a.Opts.Resume != "" {
		return "resume"
	}
	return "startup"
}

func (a *App) openSession(o Options) error {
	var path string
	switch {
	case o.Resume != "":
		info, err := session.Find(a.Home, a.Root, o.Resume)
		if err != nil {
			return err
		}
		path = info.Path
	case o.Continue:
		list, err := session.List(a.Home, a.Root)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return errors.New("no previous session in this project to continue")
		}
		path = list[0].Path
	}
	if path != "" {
		s, history, err := session.Open(path)
		if err != nil {
			return err
		}
		a.Session = s
		a.resumed = history
		return nil
	}
	s, err := session.Create(a.Home, a.Root, a.ModelKey)
	if err != nil {
		return err
	}
	a.Session = s
	return nil
}

// ValidTarget checks a deployment target name.
func ValidTarget(t string) error {
	switch t {
	case "sandbox", "cloud", "none":
		return nil
	}
	return fmt.Errorf("unknown target %q: use sandbox (local emulator only), cloud (real accounts, every apply confirmed) or none (plan only)", t)
}

// Target returns the deployment target.
// RefreshWebTools registers the web tools with the current web settings:
// at the start and after /settings changed them.
func (a *App) RefreshWebTools() {
	free := a.Cfg.Web.FreeOn()
	a.Tools.Add(tools.WebFetchTool{NoFree: !free})
	a.Tools.Add(tools.WebSearchTool{Backend: a.Cfg.Web.Search, SearxURL: a.Cfg.Web.SearxURL, Keys: a.Cfg.StoredKeys, NoFree: !free})
}

func (a *App) Target() string { return a.Cfg.Target }

// SetTarget switches the deployment target for the rest of the session.
func (a *App) SetTarget(t string) error {
	if err := ValidTarget(t); err != nil {
		return err
	}
	a.Cfg.Target = t
	a.Tools.Add(tools.BashTool{AllowApply: t == "cloud"})
	if a.Agent != nil {
		a.Agent.Remind(TargetDescription(t))
	}
	return nil
}

// TargetDescription explains a target to the model.
func TargetDescription(t string) string {
	switch t {
	case "cloud":
		return "Deployment target is now cloud: real applies are possible with tf_apply after tf_plan, only when the user asked for them, and the user confirms every apply."
	case "none":
		return "Deployment target is now none: plan only. Do not apply anything, not even to the sandbox."
	}
	return "Deployment target is now sandbox: applies go only to the local cloud emulator with sandbox_apply; real clouds are never changed."
}

// SetGate installs the quality gate (done by the Terraform extension).
func (a *App) SetGate(g agent.Gate) { a.gateImpl = g }

// GateFor returns the gate when enabled, else nil.
func (a *App) GateFor() agent.Gate { return a.gate() }

func (a *App) gate() agent.Gate {
	if !a.Cfg.Gate.Enabled {
		return nil
	}
	return a.gateImpl
}

// Close ends the session.
func (a *App) Close() {
	// Background commands end with the session.
	a.Env.Shells.StopAll()
	for _, e := range a.extensions {
		_ = e.Close()
	}
	_ = a.guard.Close()
	if a.Session != nil {
		_ = a.Session.Close()
	}
}

func pluginCacheDir(cfg *config.Config, home string) string {
	if cfg.Terraform.PluginCacheDir != "" {
		return cfg.Terraform.PluginCacheDir
	}
	if os.Getenv("TF_PLUGIN_CACHE_DIR") != "" {
		return ""
	}
	return filepath.Join(home, "cache", "plugins")
}

func gitBranch(root string) string {
	cmd := exec.Command("git", "-C", root, "rev-parse", "--abbrev-ref", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// maxProjectDoc caps one instruction file; the prompt shows at most 40000
// characters of it anyway.
const maxProjectDoc = 64 << 10

// readMemory returns what the user taught the agent in earlier sessions:
// the project's entries first, then the user's, the newest of each kept
// when there are many.
func readMemory(root, home string) []string {
	var out []string
	for _, e := range lastN(tools.ReadMemory(tools.ProjectMemoryPath(root)), 100) {
		out = append(out, "(this project) "+e)
	}
	if home != "" {
		for _, e := range lastN(tools.ReadMemory(tools.UserMemoryPath(home)), 50) {
			out = append(out, "(all projects) "+e)
		}
	}
	return out
}

func lastN(list []string, n int) []string {
	if len(list) > n {
		return list[len(list)-n:]
	}
	return list
}

// readProjectDocs reads the instruction files named in the configuration.
// Each must be a regular file inside the project once symlinks are
// resolved, and not a protected file: a repository could otherwise link
// AGENTS.md to a credentials file, or a project config could name one, and
// its content would go to the model provider with the system prompt.
// Devices and named pipes are skipped before they are opened.
func readProjectDocs(root string, names []string, protected func(string) bool) []agent.ProjectDoc {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil
	}
	var docs []agent.ProjectDoc
	for _, n := range names {
		if n == "" || filepath.IsAbs(n) {
			continue
		}
		p := filepath.Join(root, n)
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(realRoot, real)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if protected != nil && (protected(p) || protected(real)) {
			continue
		}
		if st, err := os.Stat(real); err != nil || !st.Mode().IsRegular() {
			continue
		}
		f, err := os.Open(real)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, maxProjectDoc+1))
		f.Close()
		if err != nil {
			continue
		}
		content := string(data)
		if len(data) > maxProjectDoc {
			content = strings.ToValidUTF8(string(data[:maxProjectDoc]), "") + "\n[truncated: the file is larger than 64 KB]"
		}
		docs = append(docs, agent.ProjectDoc{Name: n, Content: content})
	}
	return docs
}

// guardDecide answers the terraform guard: a terraform, tofu or terragrunt
// call that a shell command started, often from a script the static checks
// could not see into. Forbidden calls are refused, dangerous ones need the
// user (refused when nobody can approve), the rest run.
func (a *App) guardDecide(ctx context.Context, req guard.Request) guard.Response {
	line := guard.CommandLine(req.Tool, req.Args)
	an := shellsafe.Analyze(line, shellsafe.Options{AllowApply: a.Cfg.Target == "cloud"})
	reason := strings.Join(an.Reasons, "; ")
	switch {
	case an.Risk == shellsafe.Forbidden:
		return guard.Response{Reason: reason}
	case an.Risk < shellsafe.Dangerous:
		return guard.Response{Allow: true}
	}
	var ap agent.Approver
	if a.Agent != nil {
		ap = a.Agent.Approver()
	}
	if ap == nil {
		return guard.Response{Reason: reason + "; a shell command started it, and nobody can approve it in this run"}
	}
	input, _ := json.Marshal(map[string]string{"command": line})
	action := tools.Action{Tool: "bash", Kind: tools.KindExecute, Risk: tools.RiskDangerous,
		Summary: "A shell command runs " + line, Target: line, Preview: line,
		Reasons: append([]string{"started by a running shell command (a script or program), not typed by the agent"}, an.Reasons...)}
	resp, err := ap.Approve(ctx, agent.ApprovalRequest{CallID: "guard", Tool: "bash", Input: input, Action: action, Reason: reason})
	if err != nil || !resp.Allow {
		return guard.Response{Reason: "the user declined"}
	}
	return guard.Response{Allow: true}
}
