package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/cost"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/SomnaiseResearch/terrafy/internal/scan"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func progressFn(env *tools.Env) func(string) {
	return func(s string) {
		if env.Emit != nil {
			env.Emit(tools.Progress{CallID: env.CallID, Text: s})
		}
	}
}

type dirInput struct {
	Dir string `json:"dir"`
}

const dirSchema = `{"type":"object","properties":{"dir":{"type":"string","description":"Module directory (default: working directory)"}},"additionalProperties":false}`

// InitTool runs terraform init.
type InitTool struct{ E *Engine }

func (InitTool) Name() string { return "tf_init" }
func (InitTool) Description() string {
	return "Run terraform init in a module: downloads providers and modules (shared plugin cache) and writes .terraform.lock.hcl. " +
		"backend=false (default) skips the remote backend, which validate does not need; set backend=true before tf_plan when the module has one. " +
		"upgrade=true picks newer versions within the constraints."
}
func (InitTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string"},"backend":{"type":"boolean"},"upgrade":{"type":"boolean"}},"additionalProperties":false}`)
}
func (InitTool) Kind() tools.Kind { return tools.KindExecute }
func (t InitTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Dir     string `json:"dir"`
		Backend bool   `json:"backend"`
		Upgrade bool   `json:"upgrade"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	abs, _ := env.Resolve(in.Dir)
	summary := "terraform init in " + env.Rel(abs)
	a := tools.Action{Tool: "tf_init", Kind: tools.KindExecute, Risk: tools.RiskNormal, Summary: summary, Target: env.Rel(abs), RuleHint: "tf_init", Reasons: []string{"downloads providers and modules"}}
	if in.Backend {
		a.Reasons = append(a.Reasons, "connects to the remote state backend")
	}
	return a, nil
}

func (t InitTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir     string `json:"dir"`
		Backend bool   `json:"backend"`
		Upgrade bool   `json:"upgrade"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	dir, _, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	out, err := t.E.Runner.Init(ctx, dir, in.Backend, in.Upgrade, progressFn(env))
	if err != nil {
		return tools.Errorf("init: %v", err)
	}
	t.E.Invalidate()
	text := tools.StripANSI(out.Combined())
	if out.ExitCode != 0 {
		return &tools.Result{Content: env.Limit(text), IsError: true, Summary: "init failed"}
	}
	content, summary := lastLines(text, 30), "initialized "+env.Rel(dir)
	if note, ok := lockNote(text); ok {
		content += "\n\n" + note
		summary += "; the lock file lacks other platforms"
	}
	return &tools.Result{Content: env.Limit(content), Summary: summary}
}

// lockPlatforms are the platforms a lock file needs for teams and CI.
const lockPlatforms = "terraform providers lock -platform=linux_amd64 -platform=linux_arm64 -platform=darwin_amd64 -platform=darwin_arm64"

// lockNote explains terraform's "Incomplete lock file information" warning,
// which the interface does not show: with providers from a plugin cache or
// mirror, the lock file only gets checksums for this machine's platform.
func lockNote(initOutput string) (string, bool) {
	if !strings.Contains(initOutput, "Incomplete lock file information") {
		return "", false
	}
	return "The lock file now has checksums only for this machine's platform, so terraform init on another one (a Linux CI runner, a colleague's laptop) fails its checksum check. " +
		"Add the other platforms and commit the lock file: " + lockPlatforms, true
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = append([]string{"..."}, lines[len(lines)-n:]...)
	}
	return strings.Join(lines, "\n")
}

// ValidateTool runs terraform validate.
type ValidateTool struct{ E *Engine }

func (ValidateTool) Name() string { return "tf_validate" }
func (ValidateTool) Description() string {
	return "Validate a module with terraform validate (initializing without a backend first if needed). Returns every error and " +
		"warning with file, line and the offending code. Run it after every change."
}
func (ValidateTool) Schema() json.RawMessage { return json.RawMessage(dirSchema) }
func (ValidateTool) Kind() tools.Kind        { return tools.KindExecute }
func (t ValidateTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in dirInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	abs, _ := env.Resolve(in.Dir)
	if unit, ok := terragruntUnit(env, in.Dir); ok {
		a := tools.Action{Tool: "tf_validate", Kind: tools.KindExecute, Risk: tools.RiskNormal, Summary: "terragrunt validate in " + env.Rel(unit), Target: env.Rel(unit), RuleHint: "tf_validate",
			Reasons: []string{"runs terragrunt, which initializes the unit and its dependencies"}}
		terragruntRisk(&a, unit)
		return a, nil
	}
	a := tools.Action{Tool: "tf_validate", Kind: tools.KindExecute, Risk: tools.RiskSafe, Summary: "terraform validate in " + env.Rel(abs), Target: env.Rel(abs), RuleHint: "tf_validate"}
	if _, err := os.Stat(filepath.Join(abs, ".terraform")); err != nil {
		a.Risk = tools.RiskNormal
		a.Reasons = []string{"runs terraform init -backend=false first (downloads providers)"}
	}
	return a, nil
}

func (t ValidateTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in dirInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if unit, ok := terragruntUnit(env, in.Dir); ok {
		stdout, stderr, code, err := runTerragrunt(ctx, unit, 15*time.Minute, "validate", "-no-color")
		if err != nil {
			return tools.Errorf("%v", err)
		}
		out := strings.TrimSpace(tools.StripANSI(stdout + "\n" + stderr))
		if code != 0 {
			return &tools.Result{Content: env.Limit(out), IsError: true, Summary: "terragrunt validate failed"}
		}
		return &tools.Result{Content: env.Limit("Success: the unit is valid (terragrunt validate).\n" + tail(out, 1500)), Summary: "valid (terragrunt)"}
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	dir, _, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	res, err := t.E.Runner.Validate(ctx, dir, true, progressFn(env))
	t.E.Invalidate()
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if res.Valid && res.Warnings == 0 {
		return &tools.Result{Content: "Success: the configuration is valid.", Summary: "valid"}
	}
	text := terraform.FormatDiagnostics(dir, res.Diagnostics)
	head := fmt.Sprintf("valid: %v, %d errors, %d warnings\n", res.Valid, res.Errors, res.Warnings)
	return &tools.Result{Content: env.Limit(head + text), IsError: !res.Valid, Summary: fmt.Sprintf("%d errors, %d warnings", res.Errors, res.Warnings)}
}

// FmtTool formats Terraform files.
type FmtTool struct{ E *Engine }

func (FmtTool) Name() string { return "tf_fmt" }
func (FmtTool) Description() string {
	return "Format Terraform files with terraform fmt (recursive from dir). check=true only lists files that would change."
}
func (FmtTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"dir":{"type":"string"},"check":{"type":"boolean"}},"additionalProperties":false}`)
}
func (FmtTool) Kind() tools.Kind { return tools.KindEdit }
func (t FmtTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Dir   string `json:"dir"`
		Check bool   `json:"check"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	abs, _ := env.Resolve(in.Dir)
	risk := tools.RiskNormal
	if in.Check {
		risk = tools.RiskSafe
	}
	return tools.Action{Tool: "tf_fmt", Kind: tools.KindEdit, Risk: risk, Summary: "terraform fmt in " + env.Rel(abs), Target: env.Rel(abs), Paths: []string{abs}, RuleHint: "tf_fmt"}, nil
}

func (t FmtTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir   string `json:"dir"`
		Check bool   `json:"check"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	abs, _ := env.Resolve(in.Dir)
	args := []string{"fmt", "-recursive", "-list=true", "-no-color"}
	if in.Check {
		args = append(args, "-check")
	}
	// Snapshot files before formatting so /undo can revert it.
	if !in.Check {
		_ = filepath.WalkDir(abs, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && isTerraformFile(p) {
				env.Checkpoints.Snapshot(p)
			}
			if err == nil && d.IsDir() && (d.Name() == ".terraform" || d.Name() == ".git") {
				return filepath.SkipDir
			}
			return nil
		})
	}
	out, err := t.E.Runner.Run(ctx, abs, args, terraform.RunOptions{})
	if err != nil {
		return tools.Errorf("%v", err)
	}
	files := strings.Fields(strings.TrimSpace(out.Stdout))
	if out.ExitCode != 0 && !(in.Check && out.ExitCode == 3) {
		return &tools.Result{Content: tools.StripANSI(out.Combined()), IsError: true, Summary: "fmt failed"}
	}
	if len(files) == 0 {
		return &tools.Result{Content: "All files are formatted.", Summary: "formatted"}
	}
	var changed []string
	for _, f := range files {
		changed = append(changed, filepath.Join(abs, f))
	}
	verb := "Formatted"
	if in.Check {
		verb = "Would reformat"
		changed = nil
	}
	t.E.Invalidate()
	return &tools.Result{Content: verb + ": " + strings.Join(files, ", "), Summary: fmt.Sprintf("%s %d files", strings.ToLower(verb), len(files)), Changed: changed}
}

// PlanDisplay is the UI payload of a plan.
type PlanDisplay struct {
	Dir      string
	Analysis *terraform.Analysis
	// Cost is the Infracost estimate, when Infracost ran.
	Cost *cost.Estimate
}

// planCost prices a saved plan with Infracost when it is configured; the
// text is empty when it did not run.
func (e *Engine) planCost(ctx context.Context, planJSON string) (*cost.Estimate, string) {
	if e.Cfg.Cost.Infracost == "off" || !cost.Available() {
		return nil, ""
	}
	est, err := cost.FromPlan(ctx, planJSON)
	if err != nil {
		return nil, "\nCost: " + err.Error()
	}
	text := "\n" + est.Summary()
	if over := est.Over(e.Cfg.Cost.MaxMonthlyIncrease, e.Cfg.Cost.MaxMonthlyTotal); len(over) > 0 {
		text += "\nOVER THE BUDGET: " + strings.Join(over, "; ") + ". tf_apply refuses this plan: make the change cheaper, or ask " +
			"the user to raise [cost] max_monthly_increase or max_monthly_total in their own configuration."
	}
	return est, text
}

// PlanTool runs terraform plan and analyzes the blast radius.
type PlanTool struct{ E *Engine }

func (PlanTool) Name() string { return "tf_plan" }
func (PlanTool) Description() string {
	return "Run terraform plan in a module and return the blast radius: counts per action, every change ranked by risk (destroying " +
		"stateful resources is critical; IAM, firewall and public exposure are high), replacement reasons, drift and possible renames " +
		"that need moved blocks. Uses the user's cloud credentials read-only; nothing is applied. Needs init with backend=true for remote state. " +
		"Without credentials it plans offline against a local terraform.tfstate when there is one (AWS, no refresh); otherwise it cannot run, and the quality gate's offline checks are what you have."
}
func (PlanTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string"},
"vars":{"type":"object","additionalProperties":{"type":"string"},"description":"-var values"},
"var_files":{"type":"array","items":{"type":"string"}},
"targets":{"type":"array","items":{"type":"string"},"description":"-target addresses (use sparingly); globs such as module.app.* or aws_instance.* are expanded"},
"exclude":{"type":"array","items":{"type":"string"},"description":"Resources or modules to leave out (globs allowed): everything else is planned with -target, except what depends on them, which is listed"},
"destroy":{"type":"boolean","description":"plan a full destroy (only to show what it would remove)"},
"refresh_only":{"type":"boolean","description":"detect drift without proposing changes"},
"refresh":{"type":"boolean","description":"false skips refreshing state (faster, offline-friendly)"},
"workspace":{"type":"string","description":"CLI workspace to plan (terraform workspace); default the selected one, which the result names"},
"generate_config_out":{"type":"string","description":"With import blocks: file name (in the module dir) where Terraform writes generated configuration for the imported resources"}},
"additionalProperties":false}`)
}
func (PlanTool) Kind() tools.Kind { return tools.KindExecute }

type planInput struct {
	Dir         string            `json:"dir"`
	Vars        map[string]string `json:"vars"`
	VarFiles    []string          `json:"var_files"`
	Targets     []string          `json:"targets"`
	Exclude     []string          `json:"exclude"`
	Destroy     bool              `json:"destroy"`
	RefreshOnly bool              `json:"refresh_only"`
	Refresh     *bool             `json:"refresh"`
	GenConfig   string            `json:"generate_config_out"`
	Workspace   string            `json:"workspace"`
}

func (t PlanTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in planInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	abs, _ := env.Resolve(in.Dir)
	if unit, ok := terragruntUnit(env, in.Dir); ok {
		a := tools.Action{Tool: "tf_plan", Kind: tools.KindExecute, Risk: tools.RiskNormal, Summary: "terragrunt plan in " + env.Rel(unit),
			Target: env.Rel(unit), RuleHint: "tf_plan", Reasons: []string{"reads state and cloud APIs with your credentials (no changes)", "runs terragrunt, which initializes the unit and its dependencies"}}
		terragruntRisk(&a, unit)
		return a, nil
	}
	a := tools.Action{Tool: "tf_plan", Kind: tools.KindExecute, Risk: tools.RiskNormal, Summary: "terraform plan in " + env.Rel(abs),
		Target: env.Rel(abs), RuleHint: "tf_plan", Reasons: []string{"reads state and cloud APIs with your credentials (no changes)"}}
	execRisk(&a, abs, "plan")
	return a, nil
}

func (t PlanTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in planInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if unit, ok := terragruntUnit(env, in.Dir); ok {
		a, planJSON, err := t.E.terragruntPlan(ctx, unit)
		if err != nil {
			msg := tools.StripANSI(err.Error())
			return tools.Errorf("%s%s", env.Limit(msg), credentialHint(msg))
		}
		est, costText := t.E.planCost(ctx, planJSON)
		return &tools.Result{
			Content: env.Limit(a.Summary() + costText + "\nPlanned with terragrunt; the plan is saved for review only."),
			Summary: fmt.Sprintf("terragrunt: +%d ~%d ±%d -%d", a.Create, a.Update, a.Replace, a.Delete),
			Display: &PlanDisplay{Dir: env.Rel(unit) + " (terragrunt)", Analysis: a, Cost: est},
		}
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	dir, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if !m.Initialized {
		out, err := t.E.Runner.Init(ctx, dir, true, false, progressFn(env))
		if err != nil || out.ExitCode != 0 {
			msg := "init failed"
			if out != nil {
				msg = tools.StripANSI(out.Combined())
			}
			return tools.Errorf("the module is not initialized and init failed:\n%s", tail(msg, 3000))
		}
	}
	outDir := filepath.Join(t.E.Home, "plans", sanitize(dir))
	stateWarnings := t.E.StateWarnings(dir)
	targets, targeting := in.Targets, ""
	if terraform.NeedsTargeting(in.Targets, in.Exclude) {
		tg, err := t.E.Runner.ExpandTargets(ctx, dir, in.Targets, in.Exclude, nil)
		if err != nil {
			return tools.Errorf("%v", err)
		}
		targets, targeting = tg.Targets, tg.Summary()+" A targeted plan is partial: plan everything before an apply.\n\n"
	}
	var wsEnv []string
	workspace := terraform.CurrentWorkspace(dir)
	if in.Workspace != "" {
		workspace = in.Workspace
		wsEnv = []string{"TF_WORKSPACE=" + in.Workspace}
		outDir = filepath.Join(outDir, "workspace-"+sanitize(in.Workspace))
	}
	// A workspace's own variable file (env/prod.tfvars) is what the team
	// passes with -var-file; without it the plan uses the wrong values.
	varFiles, varNote := in.VarFiles, ""
	if len(varFiles) == 0 {
		for _, f := range terraform.WorkspaceVarFiles(dir, workspace) {
			if rel, err := filepath.Rel(dir, f); err == nil {
				varFiles = append(varFiles, rel)
			}
		}
		if len(varFiles) > 0 {
			varNote = "Variable files for workspace " + workspace + ": " + strings.Join(varFiles, ", ") + " (named after it; pass var_files to choose others).\n"
		}
	}
	res, err := t.E.Runner.Plan(ctx, dir, outDir, terraform.PlanOptions{
		Vars: in.Vars, VarFiles: varFiles, Targets: targets, Destroy: in.Destroy, RefreshOnly: in.RefreshOnly, Refresh: in.Refresh, GenerateConfigOut: in.GenConfig,
		OnOutput: progressFn(env), Env: wsEnv,
	})
	if err != nil {
		msg := tools.StripANSI(err.Error())
		// Without credentials but with local state, compare the
		// configuration with the recorded state offline.
		if credentialErrRE.MatchString(msg) && !in.Destroy && !in.RefreshOnly && in.GenConfig == "" && workspace == "default" {
			if _, ok := terraform.LocalState(dir); ok {
				if m, merr := terraform.ScanModule(dir); merr == nil {
					off, oerr := t.E.Runner.OfflineStatePlan(ctx, t.E.Root, dir, outDir+"-offline", m, terraform.PlanOptions{
						Vars: in.Vars, VarFiles: in.VarFiles, Targets: targets, OnOutput: progressFn(env),
					})
					if oerr == nil {
						t.E.RememberViewPlan(dir, off)
						_, prevOff := t.E.OfflinePlans(dir)
						since := sincePrevious(prevOff, off)
						note := since + "\nNo cloud credentials here, so Terrafy planned offline against terraform.tfstate without refreshing " +
							"(dummy credentials, no network). The plan compares the configuration with the recorded state: moves, updates, " +
							"replacements and destroys are real; changes made outside Terraform are not visible. This plan is never applied."
						est, costText := t.E.planCost(ctx, filepath.Join(outDir+"-offline", "terrafy.tfplan.json"))
						return &tools.Result{
							Content: env.Limit(targeting + off.Analysis.Summary() + costText + note),
							Summary: fmt.Sprintf("offline: +%d ~%d ±%d -%d", off.Analysis.Create, off.Analysis.Update, off.Analysis.Replace, off.Analysis.Delete),
							Display: &PlanDisplay{Dir: env.Rel(dir) + " (offline, against the local state)", Analysis: off.Analysis, Cost: est},
						}
					}
					msg += "\n\nAn offline plan against terraform.tfstate did not work either: " + tools.StripANSI(oerr.Error())
				}
			}
		}
		return tools.Errorf("%s%s%s", varNote, env.Limit(msg), credentialHint(msg))
	}
	res.StateWarnings = stateWarnings
	res.Workspace = in.Workspace
	t.E.RememberPlan(dir, res)
	since := sincePrevious(t.E.PreviousPlan(dir), res)
	t.E.RecordState(dir)
	est, costText := t.E.planCost(ctx, filepath.Join(outDir, "terrafy.tfplan.json"))
	t.E.rememberBudget(dir, est.Over(t.E.Cfg.Cost.MaxMonthlyIncrease, t.E.Cfg.Cost.MaxMonthlyTotal))
	summary := targeting + varNote + res.Analysis.Summary() + costText
	// Name the workspace when there are several: planning the wrong one
	// is the mistake it prevents.
	if others := terraform.LocalWorkspaces(dir); workspace != "default" || len(others) > 0 || in.Workspace != "" {
		summary = "Workspace: " + workspace + "\n\n" + summary
	}
	if len(stateWarnings) > 0 {
		summary = "STATE WARNING: " + strings.Join(stateWarnings, " ") + " Tell the user before anything else; do not apply this plan.\n\n" + summary
	}
	summary += since
	note := fmt.Sprintf("\nPlan saved to %s (JSON next to it).", res.PlanFile)
	switch t.E.target() {
	case "cloud":
		note += " Apply it with tf_apply only if the user asked for it; they confirm every apply."
	case "sandbox":
		note += " The deployment target is sandbox, so it is never applied to the real account; use sandbox_apply to test it against the emulator."
	default:
		note += " The deployment target is none: plan only."
	}
	return &tools.Result{
		Content: env.Limit(summary + note),
		Summary: stateMark(stateWarnings) + fmt.Sprintf("+%d ~%d ±%d -%d", res.Analysis.Create, res.Analysis.Update, res.Analysis.Replace, res.Analysis.Delete),
		Display: &PlanDisplay{Dir: env.Rel(dir), Analysis: res.Analysis, Cost: est},
	}
}

func sanitize(p string) string {
	return strings.Trim(strings.NewReplacer("/", "_", "\\", "_", ":", "").Replace(p), "_")
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// secrets lists the sensitive values the module's state holds: the local
// state file, or the remote state pulled into a private temporary file
// that is removed again. Values never leave this function.
func (t StateTool) secrets(ctx context.Context, env *tools.Env, dir string, m *terraform.Module, wsEnv []string) *tools.Result {
	path, ok := terraform.LocalState(dir)
	if !ok || remoteBackend(dir) || wsEnv != nil {
		out, err := t.E.Runner.Run(ctx, dir, []string{"state", "pull"}, terraform.RunOptions{Env: wsEnv})
		if err != nil || out.ExitCode != 0 || strings.TrimSpace(out.Stdout) == "" {
			return &tools.Result{Content: "The state could not be read (no state, or no access to the backend).", Summary: "no state"}
		}
		tmp, err := os.CreateTemp("", "terrafy-state-*.json")
		if err != nil {
			return tools.Errorf("%v", err)
		}
		defer os.Remove(tmp.Name())
		_, werr := tmp.WriteString(out.Stdout)
		if cerr := tmp.Close(); werr != nil || cerr != nil {
			return tools.Errorf("writing the pulled state failed")
		}
		path = tmp.Name()
	}
	secrets, err := terraform.StateSecrets(path, t.E.Schemas.Cached(m))
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if len(secrets) == 0 {
		return &tools.Result{Content: "The state holds no sensitive value.", Summary: "no secrets in state"}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The state holds %d sensitive value(s) in plain text (values not shown):\n", len(secrets))
	for _, sec := range secrets {
		line := "- " + sec.Address
		if sec.Path != "" {
			line += " " + sec.Path
		}
		if sec.Fix != "" {
			line += ": " + sec.Fix
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("Whoever reads the state reads these; rotate them if it was exposed.")
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("%d secret(s) in state", len(secrets))}
}

// StateTool inspects state read-only.
type StateTool struct{ E *Engine }

func (StateTool) Name() string { return "tf_state" }
func (StateTool) Description() string {
	return "Inspect Terraform state read-only: op=list lists resource addresses, op=show shows one resource with sensitive values masked, " +
		"op=secrets lists the sensitive values the state holds in plain text (addresses and paths, never values) with the write-only " +
		"argument or ephemeral resource that keeps each out. State files are never read directly because they contain secrets."
}
func (StateTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string"},"op":{"type":"string","enum":["list","show","secrets"]},"address":{"type":"string"},
"workspace":{"type":"string","description":"CLI workspace whose state to read; default the selected one"}},
"required":["op"],"additionalProperties":false}`)
}
func (StateTool) Kind() tools.Kind { return tools.KindExecute }
func (t StateTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Dir     string `json:"dir"`
		Op      string `json:"op"`
		Address string `json:"address"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	abs, _ := env.Resolve(in.Dir)
	return tools.Action{Tool: "tf_state", Kind: tools.KindExecute, Risk: tools.RiskNormal, Summary: "terraform state " + in.Op + " " + in.Address,
		Target: env.Rel(abs), RuleHint: "tf_state", Reasons: []string{"reads the state (may be remote)"}}, nil
}

func (t StateTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir       string `json:"dir"`
		Op        string `json:"op"`
		Address   string `json:"address"`
		Workspace string `json:"workspace"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	var wsEnv []string
	if in.Workspace != "" && in.Workspace != "default" {
		wsEnv = []string{"TF_WORKSPACE=" + in.Workspace}
	}
	if in.Op == "secrets" && wsEnv == nil {
		// A local state is read as a file; only a remote one needs
		// terraform to pull it.
		if dir, m, err := t.E.ModuleDir(env, in.Dir); err == nil {
			if _, ok := terraform.LocalState(dir); ok && !remoteBackend(dir) {
				return t.secrets(ctx, env, dir, m, nil)
			}
		}
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	dir, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if !m.Initialized {
		// state show needs the providers' schemas, and remote state needs
		// the backend: initialize like tf_plan does.
		out, err := t.E.Runner.Init(ctx, dir, true, false, progressFn(env))
		if err != nil || out.ExitCode != 0 {
			msg := "init failed"
			if out != nil {
				msg = tools.StripANSI(out.Combined())
			}
			return tools.Errorf("the module is not initialized and init failed:\n%s", tail(msg, 3000))
		}
	}
	if in.Op == "secrets" {
		return t.secrets(ctx, env, dir, m, wsEnv)
	}
	args := []string{"state", "list"}
	if in.Op == "show" {
		if in.Address == "" {
			return tools.Errorf("show needs an address")
		}
		args = []string{"state", "show", "-no-color", in.Address}
	}
	out, err := t.E.Runner.Run(ctx, dir, args, terraform.RunOptions{Env: wsEnv})
	if err != nil {
		return tools.Errorf("%v", err)
	}
	text := tools.StripANSI(out.Combined())
	if out.ExitCode != 0 && strings.Contains(text, "No state file was found") {
		return &tools.Result{Content: "This workspace has no state: no terraform.tfstate here and none in its backend. Nothing is recorded " +
			"as deployed from this workspace, so there is nothing to inspect. If the code is deployed from another workspace or backend, " +
			"renames there still need moved blocks.", Summary: "no state"}
	}
	if out.ExitCode != 0 {
		return &tools.Result{Content: env.Limit(text), IsError: true, Summary: "state " + in.Op + " failed"}
	}
	if strings.TrimSpace(text) == "" {
		text = "(state is empty)"
	}
	return &tools.Result{Content: env.Limit(text), Summary: "state " + in.Op}
}

// TestTool runs terraform test after checking whether it would create real resources.
type TestTool struct{ E *Engine }

func (TestTool) Name() string { return "tf_test" }
func (TestTool) Description() string {
	return "Run terraform test (.tftest.hcl files). Runs use command = apply by default, which creates real resources unless every " +
		"provider is mocked (mock_provider) or the run sets command = plan. Terrafy inspects the test files and asks for approval " +
		"when real resources would be created. Prefer plan runs and mock providers."
}
func (TestTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"dir":{"type":"string"},"filter":{"type":"string","description":"Only this test file"}},"additionalProperties":false}`)
}
func (TestTool) Kind() tools.Kind { return tools.KindExecute }

// testSafety inspects test files: do any runs apply against real providers?
func testSafety(dir string) (applies bool, reasons []string) {
	var files []string
	for _, d := range []string{dir, filepath.Join(dir, "tests")} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tftest.hcl") {
				files = append(files, filepath.Join(d, e.Name()))
			}
		}
	}
	// The providers the module needs; a run is safe only when every one
	// that reaches a cloud is mocked.
	needed := map[string]bool{}
	if m, err := terraform.ScanModule(dir); err == nil {
		add := func(local, src string) {
			if !helperProvider(src) {
				needed[local] = true
			}
		}
		for name, req := range m.RequiredProviders {
			add(name, terraform.FullAddress(req.Source))
		}
		for _, b := range append(append([]terraform.Block{}, m.Resources...), m.DataSources...) {
			local, src := m.ProviderFor(b.Type, b.Provider)
			add(local, terraform.FullAddress(src))
		}
	}
	parser := hclparse.NewParser()
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		hf, diags := parser.ParseHCL(src, f)
		if diags.HasErrors() || hf == nil {
			continue
		}
		body := hf.Body.(*hclsyntax.Body)
		mockedSet := map[string]bool{}
		for _, b := range body.Blocks {
			if b.Type == "mock_provider" && len(b.Labels) > 0 {
				mockedSet[b.Labels[0]] = true
			}
		}
		// One mock_provider does not make the others mocks.
		mocked := len(mockedSet) > 0
		for local := range needed {
			if !mockedSet[local] {
				mocked = false
			}
		}
		for _, b := range body.Blocks {
			if b.Type != "run" {
				continue
			}
			cmd := "apply"
			if a, ok := b.Body.Attributes["command"]; ok {
				r := a.Expr.Range()
				cmd = strings.TrimSpace(string(src[r.Start.Byte:r.End.Byte]))
			}
			if cmd == "apply" && !mocked {
				applies = true
				name := ""
				if len(b.Labels) > 0 {
					name = b.Labels[0]
				}
				reasons = append(reasons, fmt.Sprintf("%s run %q applies against real providers", filepath.Base(f), name))
			}
		}
	}
	return applies, reasons
}

// helperProvider reports whether a provider runs without a cloud account.
func helperProvider(addr string) bool {
	switch strings.TrimPrefix(addr, "registry.terraform.io/") {
	case "hashicorp/random", "hashicorp/null", "hashicorp/local", "hashicorp/tls", "hashicorp/time", "hashicorp/archive":
		return true
	}
	return false
}

func (t TestTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Dir    string `json:"dir"`
		Filter string `json:"filter"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	abs, _ := env.Resolve(in.Dir)
	a := tools.Action{Tool: "tf_test", Kind: tools.KindExecute, Risk: tools.RiskNormal, Summary: "terraform test in " + env.Rel(abs), Target: env.Rel(abs), RuleHint: "tf_test"}
	if applies, reasons := testSafety(abs); applies {
		a.Risk = tools.RiskDangerous
		a.Reasons = append(reasons, "these runs create and destroy real cloud resources")
		execRisk(&a, abs, "plan", "apply")
	} else {
		execRisk(&a, abs, "plan")
	}
	return a, nil
}

func (t TestTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir    string `json:"dir"`
		Filter string `json:"filter"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	dir, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if !m.Initialized {
		if out, err := t.E.Runner.Init(ctx, dir, false, false, progressFn(env)); err != nil || out.ExitCode != 0 {
			return tools.Errorf("init before test failed")
		}
	}
	args := []string{"test", "-no-color"}
	if in.Filter != "" {
		args = append(args, "-filter="+in.Filter)
	}
	out, err := t.E.Runner.Run(ctx, dir, args, terraform.RunOptions{OnOutput: progressFn(env)})
	if err != nil {
		return tools.Errorf("%v", err)
	}
	text := tools.StripANSI(out.Combined())
	return &tools.Result{Content: env.Limit(text), IsError: out.ExitCode != 0, Summary: lastLine(text)}
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

// ScanTool runs the security scanners.
type ScanTool struct{ E *Engine }

func (ScanTool) Name() string { return "scan" }
func (ScanTool) Description() string {
	return "Scan a module with the built-in policy pack and the installed scanners. By default the fast set runs (policy pack, TFLint, " +
		"Trivy: the same as the quality gate, which runs it anyway when the turn ends); deep=true adds checkov and KICS, which take a minute or more: " +
		"use deep only when the user asks for a full security review or audit. Findings of different tools " +
		"about the same issue are merged and ranked by severity; high ratings from a single scanner are marked advisory. Fix the " +
		"configuration rather than suppressing findings. deployed=true checks what is deployed instead: the policy pack against " +
		"the values in the states of the root modules, which include what variables and tfvars set (the code scan sees only " +
		"var.ssh_cidrs, the state the CIDRs); each finding names the code that declares the object."
}
func (ScanTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string"},
"tools":{"type":"array","items":{"type":"string","enum":["policy","trivy","checkov","tflint","kics","tfsec","terrascan"]},"description":"Exactly these scanners"},
"deep":{"type":"boolean","description":"Run every installed scanner, including the slow checkov and KICS (a minute or more); only for a full review the user asked for"},
"min_severity":{"type":"string","enum":["critical","high","medium","low","info"],"description":"default low"},
"files":{"type":"array","items":{"type":"string"},"description":"Only report findings in these files (relative to dir)"},
"deployed":{"type":"boolean","description":"Check what is deployed instead of the code: the policy pack against the states of the root modules (dir: one root module), each finding with the code that declares the object. Finds what variables and tfvars set, which the code scan cannot see"},
"remote":{"type":"boolean","description":"With deployed: also pull remote states (needs credentials for the backend)"},
"workspace":{"type":"string","description":"With deployed: the CLI workspace whose state to check; default the selected one"}},
"additionalProperties":false}`)
}
func (ScanTool) Kind() tools.Kind   { return tools.KindExecute }
func (ScanTool) ParallelSafe() bool { return true }
func (t ScanTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Dir      string `json:"dir"`
		Deployed bool   `json:"deployed"`
		Remote   bool   `json:"remote"`
	}
	_ = tools.Decode(input, &in)
	abs, _ := env.Resolve(in.Dir)
	if in.Deployed {
		// As tf_query: local states are read in process, and no value
		// reaches the model but in a finding's address.
		a := tools.Action{Tool: "scan", Kind: tools.KindRead, Risk: tools.RiskSafe, Summary: "Security check of what is deployed", Target: env.Rel(abs),
			Reasons: []string{"checks the values of local Terraform states against the policy pack, in process"}}
		if in.Remote {
			a.Kind, a.Risk = tools.KindExecute, tools.RiskNormal
			a.Reasons = append(a.Reasons, "pulls remote states with your credentials (read-only)")
		}
		return a, nil
	}
	return tools.Action{Tool: "scan", Kind: tools.KindExecute, Risk: tools.RiskSafe, Summary: "Security scan of " + env.Rel(abs), Target: env.Rel(abs)}, nil
}

func (t ScanTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir         string   `json:"dir"`
		Tools       []string `json:"tools"`
		Deep        bool     `json:"deep"`
		MinSeverity string   `json:"min_severity"`
		Files       []string `json:"files"`
		Deployed    bool     `json:"deployed"`
		Remote      bool     `json:"remote"`
		Workspace   string   `json:"workspace"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if in.Deployed {
		return t.deployedScan(ctx, env, in.Dir, in.Remote, in.Workspace, in.MinSeverity)
	}
	dir, _, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	only := in.Tools
	if len(only) == 0 && !in.Deep {
		only = t.E.Cfg.Gate.Scanners
	}
	rep := t.E.Scan(ctx, dir, t.E.ScanOptions(only))
	min := in.MinSeverity
	if min == "" {
		min = t.E.Cfg.Scanners.MinSeverity
	}
	rep.Findings = scan.Filter(rep.Findings, min, in.Files)
	rep.Counts = map[string]int{}
	for _, f := range rep.Findings {
		rep.Counts[f.Severity]++
	}
	text := scan.FormatReport(rep, 60)
	return &tools.Result{Content: env.Limit(text), Summary: fmt.Sprintf("%d findings (%d critical, %d high)", len(rep.Findings), rep.Counts["critical"], rep.Counts["high"]), Display: rep}
}

// ApplyTool applies the last plan of a module to a real cloud account.
type ApplyTool struct{ E *Engine }

func (ApplyTool) Name() string { return "tf_apply" }
func (ApplyTool) Description() string {
	return "Apply the plan you just created with tf_plan to the real cloud account. Only works when the deployment target is cloud. " +
		"The user sees the plan's blast radius and must confirm; never call it unless the user asked for an apply."
}
func (ApplyTool) Schema() json.RawMessage { return json.RawMessage(dirSchema) }
func (ApplyTool) Kind() tools.Kind        { return tools.KindExecute }

func (t ApplyTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in dirInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	abs, _ := env.Resolve(in.Dir)
	a := tools.Action{Tool: "tf_apply", Kind: tools.KindExecute, Risk: tools.RiskDangerous, Summary: "terraform apply in " + env.Rel(abs), Target: env.Rel(abs)}
	workspace := terraform.CurrentWorkspace(abs)
	if p := t.E.LastPlan(abs); p != nil && p.Workspace != "" {
		workspace = p.Workspace
	}
	if rule, ok := protectedEnv(t.E.Cfg.Standards, env.Rel(abs), workspace); ok {
		a.Risk = tools.RiskForbidden
		a.Reasons = []string{"the team standards protect this environment (" + rule + "): Terrafy never applies it; hand the plan to the team's pipeline"}
		return a, nil
	}
	if target := t.E.target(); target != "cloud" {
		a.Risk = tools.RiskForbidden
		a.Reasons = []string{"the deployment target is " + target + ", so real applies are off (the user can switch with /target cloud or --target cloud)"}
		return a, nil
	}
	if over := t.E.OverBudget(abs); len(over) > 0 {
		a.Risk = tools.RiskForbidden
		a.Reasons = []string{"the plan is over the team's budget: " + strings.Join(over, "; ")}
		return a, nil
	}
	p := t.E.LastPlan(abs)
	if p == nil {
		a.Reasons = []string{"no plan from tf_plan in this session for this module"}
		return a, nil
	}
	a.Preview = p.Analysis.Summary()
	a.Reasons = append(append([]string(nil), p.StateWarnings...), "changes real infrastructure in your cloud account")
	execRisk(&a, abs, "apply")
	return a, nil
}

func (t ApplyTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in dirInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if t.E.target() != "cloud" {
		return tools.Errorf("the deployment target is %s; real applies are off", t.E.target())
	}
	dir, _, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if over := t.E.OverBudget(dir); len(over) > 0 {
		return tools.Errorf("the plan is over the team's budget: %s; make the change cheaper, or ask the user to raise the limits in [cost]", strings.Join(over, "; "))
	}
	p := t.E.LastPlan(dir)
	workspace := terraform.CurrentWorkspace(dir)
	if p != nil && p.Workspace != "" {
		workspace = p.Workspace
	}
	if rule, ok := protectedEnv(t.E.Cfg.Standards, env.Rel(dir), workspace); ok {
		return tools.Errorf("the team standards protect this environment (%s): Terrafy never applies it; hand the plan to the team's pipeline", rule)
	}
	if p == nil || p.PlanFile == "" {
		return tools.Errorf("run tf_plan first; tf_apply only applies a plan created in this session")
	}
	if _, err := os.Stat(p.PlanFile); err != nil {
		return tools.Errorf("the saved plan is gone; run tf_plan again")
	}
	var applyEnv []string
	if p.Workspace != "" {
		applyEnv = []string{"TF_WORKSPACE=" + p.Workspace}
	}
	out, err := t.E.Runner.Run(ctx, dir, []string{"apply", "-input=false", "-no-color", p.PlanFile}, terraform.RunOptions{OnOutput: progressFn(env), Env: applyEnv})
	if err != nil {
		return tools.Errorf("%v", err)
	}
	t.E.RememberPlan(dir, nil)
	_ = os.Remove(p.PlanFile)
	t.E.Invalidate()
	t.E.RecordState(dir)
	text := tools.StripANSI(out.Combined())
	if out.ExitCode != 0 {
		return &tools.Result{Content: env.Limit(text), IsError: true, Summary: "apply failed"}
	}
	return &tools.Result{Content: env.Limit(lastLines(text, 40)), Summary: "applied"}
}

// stateMark leads a plan's summary line when its state looked wrong.
func stateMark(warnings []string) string {
	if len(warnings) == 0 {
		return ""
	}
	return "STATE WARNING (an older or another state): "
}

// sincePrevious says how a plan differs from the module's previous plan
// in this session, so the agent sees what its last edit changed: an
// action that went away, a replacement that is gone, other values.
func sincePrevious(prev, cur *terraform.PlanResult) string {
	if prev == nil || cur == nil || prev.Plan == nil || cur.Plan == nil || prev.Workspace != cur.Workspace {
		return ""
	}
	deltas := terraform.ComparePlans(prev.Plan, cur.Plan)
	if len(deltas) == 0 {
		return "\n\nSince the previous plan of this module: the same changes."
	}
	return "\n\nSince the previous plan of this module:\n" + strings.TrimRight(terraform.FormatPlanDeltas(deltas, "the previous plan", "this one", 15), "\n")
}
