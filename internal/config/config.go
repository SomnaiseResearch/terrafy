// Package config loads layered configuration: built-in defaults, the user
// file, the project file, a git-ignored local project file, environment
// variables and finally command-line flags.
package config

import "github.com/SomnaiseResearch/terrafy/internal/brand"

// Config is the merged configuration of one session.
type Config struct {
	// Model is the main model as "provider/model", e.g. "anthropic/claude-opus-5-5".
	Model string `toml:"model" json:"model"`
	// SmallModel, when set, runs explore sub-agents (the task tool) more
	// cheaply. Reviews and the main conversation use Model.
	SmallModel string `toml:"small_model" json:"small_model"`
	// GoalModel, when set, judges /goal and --goal instead of the main
	// model: a second model checks the work independently.
	GoalModel string `toml:"goal_model" json:"goal_model"`
	// Effort is the reasoning effort: low, medium, high, xhigh or max.
	Effort string `toml:"effort" json:"effort"`
	// MaxTurns bounds the number of model requests per user message.
	MaxTurns int `toml:"max_turns" json:"max_turns"`
	// MaxOutputTokens caps a single model response.
	MaxOutputTokens int `toml:"max_output_tokens" json:"max_output_tokens"`
	// Target is where infrastructure changes may go: "sandbox" (only the
	// local cloud emulator, the default), "cloud" (real accounts, every
	// apply confirmed by the user) or "none" (plan only, no applies at all).
	Target string `toml:"target" json:"target"`

	Providers   map[string]Provider      `toml:"providers" json:"providers"`
	Models      map[string]ModelOverride `toml:"models" json:"models"`
	Permissions Permissions              `toml:"permissions" json:"permissions"`
	Terraform   Terraform                `toml:"terraform" json:"terraform"`
	Gate        Gate                     `toml:"gate" json:"gate"`
	Scanners    Scanners                 `toml:"scanners" json:"scanners"`
	Hooks       map[string][]HookMatcher `toml:"hooks" json:"hooks"`
	MCPServers  map[string]MCPServer     `toml:"mcp_servers" json:"mcp_servers"`
	// StoredKeys are API keys entered in the interface (credentials.toml),
	// by provider; environment variables and config keys come first.
	StoredKeys map[string]string `toml:"-" json:"-"`
	Sandbox    Sandbox           `toml:"sandbox" json:"sandbox"`
	Cloud      Cloud             `toml:"cloud" json:"cloud"`
	UI         UI                `toml:"ui" json:"ui"`
	Context    Context           `toml:"context" json:"context"`
	Web        Web               `toml:"web" json:"web"`
	Policy     Policy            `toml:"policy" json:"policy"`
	Standards  Standards         `toml:"standards" json:"standards"`
	Cost       Cost              `toml:"cost" json:"cost"`
}

// Cost configures cost estimates of plans.
type Cost struct {
	// Infracost prices plans when infracost is installed and has an API
	// key: "auto" (default) or "off". Infracost sends resource types and
	// attributes to its pricing API.
	Infracost string `toml:"infracost" json:"infracost"`
	// MaxMonthlyIncrease is how much one change may raise a module's
	// monthly cost, in the currency Infracost reports; 0 sets no limit.
	MaxMonthlyIncrease float64 `toml:"max_monthly_increase" json:"max_monthly_increase,omitempty"`
	// MaxMonthlyTotal is what a module may cost per month after a change;
	// 0 sets no limit.
	MaxMonthlyTotal float64 `toml:"max_monthly_total" json:"max_monthly_total,omitempty"`
}

// Limits says whether a budget is set.
func (c Cost) Limits() bool { return c.MaxMonthlyIncrease > 0 || c.MaxMonthlyTotal > 0 }

// Policy configures the built-in Rego policy checks.
// Standards are rules of the team that the quality gate enforces and the
// agent follows from the start.
type Standards struct {
	// RequiredTags are tag keys every resource that takes tags carries
	// (labels on Google Cloud): set on the resource, or through the AWS
	// provider's default_tags or the Google provider's default_labels.
	RequiredTags []string `toml:"required_tags" json:"required_tags,omitempty"`
	// AllowedRegions are the regions (AWS, Google Cloud) and locations
	// (Azure) that providers and resources may use.
	AllowedRegions []string `toml:"allowed_regions" json:"allowed_regions,omitempty"`
	// RequireCMK requires customer managed KMS keys on AWS data stores.
	RequireCMK bool `toml:"require_cmk" json:"require_cmk,omitempty"`
	// AllowedModuleSources are glob patterns of the module sources calls
	// may use (app.terraform.io/acme/*, git::https://github.com/acme/*);
	// local modules are always allowed. Empty allows every source.
	AllowedModuleSources []string `toml:"allowed_module_sources" json:"allowed_module_sources,omitempty"`
	// Protected are environments Terrafy never applies: root module
	// directories (envs/prod), or a workspace of one as dir:workspace
	// (infra:prod, *:prod for every root module).
	Protected []string `toml:"protected" json:"protected,omitempty"`
}

// Checked says whether the gate has standards to check in the code;
// protected environments are enforced by tf_apply instead.
func (s Standards) Checked() bool {
	return len(s.RequiredTags) > 0 || len(s.AllowedRegions) > 0 || s.RequireCMK || len(s.AllowedModuleSources) > 0
}

type Policy struct {
	// Profile is "baseline" (high-confidence rules), "cis" (every rule,
	// including the CIS controls that are a matter of policy) or "off".
	Profile string `toml:"profile" json:"profile"`
	// Dirs holds extra .rego files (project dirs only when trusted).
	Dirs []string `toml:"dirs" json:"dirs,omitempty"`
	// IAMActions checks IAM action names against the AWS service reference
	// ("auto", the default, when it is reachable; "off" never fetches it).
	IAMActions string `toml:"iam_actions" json:"iam_actions,omitempty"`
}

// Web configures web search.
type Web struct {
	// Search is "auto" or one service: brave, tavily, exa, searxng,
	// parallel, exa-free, keenable or duckduckgo.
	Search string `toml:"search" json:"search"`
	// SearxURL is the base URL of a SearXNG instance.
	SearxURL string `toml:"searx_url" json:"searx_url,omitempty"`
	// Free uses the services that need no key (Parallel, Exa, Keenable
	// in turn, DuckDuckGo last) when no key answers; on by default.
	Free *bool `toml:"free" json:"free,omitempty"`
}

// FreeOn reports whether the free web services may be used.
func (w Web) FreeOn() bool { return w.Free == nil || *w.Free }

// Provider configures one model provider.
type Provider struct {
	// Type selects the wire protocol: "anthropic" or "openai" (Chat Completions).
	Type string `toml:"type" json:"type"`
	// BaseURL overrides the API endpoint.
	BaseURL string `toml:"base_url" json:"base_url,omitempty"`
	// APIKeyEnv names the environment variable holding the key.
	APIKeyEnv string `toml:"api_key_env" json:"api_key_env,omitempty"`
	// APIKey is a literal key. Prefer APIKeyEnv; keys in files leak.
	APIKey string `toml:"api_key" json:"-"`
	// Headers are sent with every request.
	Headers map[string]string `toml:"headers" json:"headers,omitempty"`
	// Models lists model ids offered in the model picker.
	Models []string `toml:"models" json:"models,omitempty"`
	// MaxTokensField is "max_tokens" or "max_completion_tokens" (OpenAI protocol).
	MaxTokensField string `toml:"max_tokens_field" json:"max_tokens_field,omitempty"`
	// ReplayReasoning sends reasoning text back on assistant turns (OpenAI protocol).
	ReplayReasoning bool `toml:"replay_reasoning" json:"replay_reasoning,omitempty"`
	// ReasoningEffort enables the reasoning_effort field (OpenAI protocol).
	ReasoningEffort bool `toml:"reasoning_effort" json:"reasoning_effort,omitempty"`
	// Fallbacks enables server-side refusal fallbacks (Anthropic protocol).
	Fallbacks *bool `toml:"fallbacks" json:"fallbacks,omitempty"`
}

// ModelOverride adds or corrects metadata for one model id.
type ModelOverride struct {
	ContextWindow   int     `toml:"context_window" json:"context_window,omitempty"`
	MaxOutput       int     `toml:"max_output" json:"max_output,omitempty"`
	InputPrice      float64 `toml:"input_price" json:"input_price,omitempty"`
	OutputPrice     float64 `toml:"output_price" json:"output_price,omitempty"`
	CacheReadPrice  float64 `toml:"cache_read_price" json:"cache_read_price,omitempty"`
	CacheWritePrice float64 `toml:"cache_write_price" json:"cache_write_price,omitempty"`
	Reasoning       *bool   `toml:"reasoning" json:"reasoning,omitempty"`
}

// Permissions controls what the agent may do without asking.
type Permissions struct {
	// Mode is one of: default, accept-edits, plan, auto.
	Mode string `toml:"mode" json:"mode"`
	// Allow, Ask and Deny hold rules like "bash(terraform plan*)" or "edit(modules/**)".
	Allow []string `toml:"allow" json:"allow,omitempty"`
	Ask   []string `toml:"ask" json:"ask,omitempty"`
	Deny  []string `toml:"deny" json:"deny,omitempty"`
	// AllowApply unlocks terraform apply/destroy against real clouds after an
	// explicit confirmation. Off by default: only sandboxes are applied to.
	AllowApply bool `toml:"allow_apply" json:"allow_apply"`
	// ProtectedPaths are never read or written (state files, credentials).
	ProtectedPaths []string `toml:"protected_paths" json:"protected_paths,omitempty"`
	// ShellSandbox confines shell commands so they cannot read state files
	// and private keys ("auto", the default, where the platform supports
	// it; "off").
	ShellSandbox string `toml:"shell_sandbox" json:"shell_sandbox,omitempty"`
	// TerraformGuard checks every terraform, tofu and terragrunt that a
	// shell command starts, also from scripts (default on; "off" turns it
	// off).
	TerraformGuard string `toml:"terraform_guard" json:"terraform_guard,omitempty"`
}

// Terraform configures the Terraform or OpenTofu binary.
type Terraform struct {
	// Binary is "terraform", "tofu" or a path. Empty means auto-detect.
	Binary string `toml:"binary" json:"binary,omitempty"`
	// PluginCacheDir is shared across workspaces to avoid repeated provider downloads.
	PluginCacheDir string `toml:"plugin_cache_dir" json:"plugin_cache_dir,omitempty"`
	// AutoFormat runs the formatter on every .tf file the agent writes.
	AutoFormat bool `toml:"auto_format" json:"auto_format"`
	// Timeout for a single terraform command, e.g. "10m".
	Timeout string `toml:"timeout" json:"timeout,omitempty"`
	// Install fetches a Terraform release that meets the project's
	// .terraform-version and required_version when the installed one
	// does not, or none is installed: "auto" (default) or "off".
	Install string `toml:"install" json:"install,omitempty"`
}

// Gate configures the quality gate that runs before the agent finishes a turn.
type Gate struct {
	Enabled bool `toml:"enabled" json:"enabled"`
	// MaxRounds bounds how often the gate sends the agent back to fix findings.
	MaxRounds int `toml:"max_rounds" json:"max_rounds"`
	// Validate runs terraform validate when the workspace is initialized.
	Validate bool `toml:"validate" json:"validate"`
	// Lint runs tflint when installed.
	Lint bool `toml:"lint" json:"lint"`
	// Security runs the security scanners when installed.
	Security bool `toml:"security" json:"security"`
	// FailOn is the lowest finding severity that blocks: critical, high, medium, low.
	FailOn string `toml:"fail_on" json:"fail_on"`
	// Scanners run in the gate. The gate runs after every turn that
	// changed .tf files, so it uses fast scanners; checkov and kics stay
	// available for explicit scans.
	Scanners []string `toml:"scanners" json:"scanners"`
	// ScanTimeout bounds one scanner run inside the gate, e.g. "90s".
	ScanTimeout string `toml:"scan_timeout" json:"scan_timeout"`
	// MockPlan plans changed modules offline with mocked providers after
	// validate: "note" reports problems, "block" makes them blocking,
	// "off" skips the stage.
	MockPlan string `toml:"mock_plan" json:"mock_plan"`
	// Deploy applies changed AWS root modules in the local sandbox and
	// destroys them again, after every other stage passed: "off" (default),
	// "note" reports failures, "block" makes them blocking. Configurations
	// that run local programs (local-exec, external) are never deployed
	// automatically. Needs Docker; results are cached per content.
	Deploy string `toml:"deploy" json:"deploy"`
	// DeployTimeout bounds one sandbox deployment, e.g. "5m".
	DeployTimeout string `toml:"deploy_timeout" json:"deploy_timeout"`
}

// Scanners configures the security scanners.
type Scanners struct {
	// Enabled restricts scanning to these tools. Empty means every installed one.
	Enabled []string `toml:"enabled" json:"enabled,omitempty"`
	// Disabled removes tools from the set.
	Disabled []string `toml:"disabled" json:"disabled,omitempty"`
	// MinSeverity hides findings below this severity.
	MinSeverity string `toml:"min_severity" json:"min_severity"`
	// Timeout for one scanner run, e.g. "5m".
	Timeout string `toml:"timeout" json:"timeout,omitempty"`
}

// HookMatcher groups hook commands for tools whose name matches Matcher.
// The shape follows the widely used Claude Code hook configuration.
type HookMatcher struct {
	Matcher string        `toml:"matcher" json:"matcher,omitempty"`
	Hooks   []HookCommand `toml:"hooks" json:"hooks"`
}

// HookCommand is one hook command.
type HookCommand struct {
	Type    string `toml:"type" json:"type"`
	Command string `toml:"command" json:"command"`
	// Timeout in seconds.
	Timeout int `toml:"timeout" json:"timeout,omitempty"`
}

// MCPServer configures one Model Context Protocol server.
type MCPServer struct {
	// Type is "stdio" (default when Command is set) or "http".
	Type     string            `toml:"type" json:"type,omitempty"`
	Command  string            `toml:"command" json:"command,omitempty"`
	Args     []string          `toml:"args" json:"args,omitempty"`
	Env      map[string]string `toml:"env" json:"env,omitempty"`
	URL      string            `toml:"url" json:"url,omitempty"`
	Headers  map[string]string `toml:"headers" json:"headers,omitempty"`
	Disabled bool              `toml:"disabled" json:"disabled,omitempty"`
	// Timeout limits one tool call, in seconds (default 300).
	Timeout int `toml:"timeout" json:"timeout,omitempty"`
}

// Sandbox configures the local cloud emulator used for safe applies.
type Sandbox struct {
	// Engine is "auto", "aws-emulator", "floci", "moto" or "localstack".
	Engine string `toml:"engine" json:"engine"`
	// Image overrides the container image.
	Image string `toml:"image" json:"image,omitempty"`
	// Port is the host port of the emulator gateway.
	Port int `toml:"port" json:"port"`
	// Endpoint points at an already running emulator instead of starting one.
	Endpoint string `toml:"endpoint" json:"endpoint,omitempty"`
}

// Cloud configures read-only cloud context (the cloud_context tool). Set
// enabled = false to keep the agent out of an account entirely; profile,
// region, subscription and project are the defaults it uses.
type Cloud struct {
	// Main is the cloud to build for when a request names none: aws,
	// azure or gcp; empty or auto leaves it to the workspace.
	Main  string     `toml:"main" json:"main"`
	AWS   AWSCloud   `toml:"aws" json:"aws"`
	Azure AzureCloud `toml:"azure" json:"azure"`
	GCP   GCPCloud   `toml:"gcp" json:"gcp"`
}

// AWSCloud configures AWS discovery.
type AWSCloud struct {
	Enabled bool   `toml:"enabled" json:"enabled"`
	Profile string `toml:"profile" json:"profile,omitempty"`
	Region  string `toml:"region" json:"region,omitempty"`
}

// AzureCloud configures Azure discovery.
type AzureCloud struct {
	Enabled      bool   `toml:"enabled" json:"enabled"`
	Subscription string `toml:"subscription" json:"subscription,omitempty"`
}

// GCPCloud configures Google Cloud discovery.
type GCPCloud struct {
	Enabled bool   `toml:"enabled" json:"enabled"`
	Project string `toml:"project" json:"project,omitempty"`
	Region  string `toml:"region" json:"region,omitempty"`
}

// UI configures the terminal interface.
type UI struct {
	// Theme is "auto", "dark" or "light".
	Theme string `toml:"theme" json:"theme"`
	// ShowThinking false hides model reasoning (the older switch; thinking
	// = "off" does the same).
	ShowThinking bool `toml:"show_thinking" json:"show_thinking"`
	// Thinking is how model reasoning shows: "line" (one line; ctrl+o
	// shows it in full), "full" or "off".
	Thinking string `toml:"thinking" json:"thinking"`
	// Notify is how Terrafy calls the user back when a long turn ends or
	// it waits for an answer while the terminal is in the background:
	// "auto" (a desktop notification and the bell), "bell" or "off".
	Notify string `toml:"notify" json:"notify"`
}

// ThinkingMode is how reasoning shows: line, full or off. A thinking value
// wins over the older show_thinking switch.
func (u UI) ThinkingMode() string {
	switch {
	case u.Thinking != "":
		return u.Thinking
	case !u.ShowThinking:
		return "off"
	}
	return "line"
}

// NotifyMode is how Terrafy calls the user back: auto, bell or off.
func (u UI) NotifyMode() string {
	if u.Notify == "" {
		return "auto"
	}
	return u.Notify
}

// Context configures what is put into the model context.
type Context struct {
	// Management is "self" (the model manages its context, as in the
	// Freehand harness), "auto" (compaction at CompactAt) or "off".
	Management string `toml:"management" json:"management"`
	// ProjectFiles are read from the project root into every session.
	ProjectFiles []string `toml:"project_files" json:"project_files"`
	// MapBudget is the size in bytes of the workspace map in the system prompt.
	MapBudget int `toml:"map_budget" json:"map_budget"`
	// CompactAt is the share of the context window that triggers compaction.
	CompactAt float64 `toml:"compact_at" json:"compact_at"`
	// ToolOutputLimit is the maximum characters of one tool result.
	ToolOutputLimit int `toml:"tool_output_limit" json:"tool_output_limit"`
	// Tools is "auto" (default): a model whose context window is below
	// 48,000 tokens gets the core tools and loads others with tool_search;
	// "all" offers every tool, "core" always only the core ones.
	Tools string `toml:"tools" json:"tools,omitempty"`
}

// Defaults returns the built-in configuration.
func Defaults() *Config {
	return &Config{
		Model:           "",
		Target:          "sandbox",
		Effort:          "high",
		MaxTurns:        200,
		MaxOutputTokens: 64000,
		Providers:       map[string]Provider{},
		Models:          map[string]ModelOverride{},
		Permissions: Permissions{
			Mode: "default",
			ProtectedPaths: []string{
				"**/*.tfstate",
				"**/*.tfstate.backup",
				"**/.terraform/**/terraform.tfstate",
				"**/.aws/credentials",
				"**/.azure/**",
				"**/.config/gcloud/**",
				"**/*.pem",
				"**/id_rsa*",
				"**/id_ed25519*",
				"**/.env",
				"**/.env.*",
				"**/.terrafy/credentials.toml",
			},
		},
		Terraform: Terraform{AutoFormat: true, Timeout: "15m", Install: "auto"},
		Gate: Gate{
			Enabled:       true,
			MaxRounds:     3,
			Validate:      true,
			Lint:          true,
			Security:      true,
			FailOn:        "high",
			Scanners:      []string{"policy", "tflint", "trivy"},
			ScanTimeout:   "90s",
			MockPlan:      "note",
			Deploy:        "off",
			DeployTimeout: "5m",
		},
		Scanners:   Scanners{MinSeverity: "low", Timeout: "2m"},
		Hooks:      map[string][]HookMatcher{},
		MCPServers: map[string]MCPServer{},
		Sandbox:    Sandbox{Engine: "auto"},
		UI:         UI{Theme: "auto", ShowThinking: true, Notify: "auto"},
		Web:        Web{Search: "auto"},
		Policy:     Policy{Profile: "baseline"},
		Cost:       Cost{Infracost: "auto"},
		Cloud: Cloud{
			AWS:   AWSCloud{Enabled: true},
			Azure: AzureCloud{Enabled: true},
			GCP:   GCPCloud{Enabled: true},
		},
		Context: Context{
			Management:      "self",
			ProjectFiles:    []string{brand.ProjectFile, "AGENTS.md", "CLAUDE.md"},
			MapBudget:       12000,
			CompactAt:       0.8,
			ToolOutputLimit: 30000,
		},
	}
}
