package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/iamref"
	"github.com/SomnaiseResearch/terrafy/internal/sandbox"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// SandboxApplyTool proves a configuration deploys, against a local emulator.
type SandboxApplyTool struct{ E *Engine }

func (SandboxApplyTool) Name() string { return "sandbox_apply" }
func (SandboxApplyTool) Description() string {
	return "Prove that a root module deploys: copy the project, apply it against a local AWS emulator in Docker (never a real " +
		"account; the provider is pinned to the emulator account), collect outputs, run optional verification commands against the " +
		"emulator (e.g. aws s3api get-bucket-encryption --bucket NAME) and destroy everything again. Leftovers of earlier runs under " +
		"the configuration's names are removed first, and a destroy report names what stayed (in the state, or beside Terraform such " +
		"as a Lambda's log group, which it removes). Apply errors reveal problems " +
		"validate and plan cannot see. With iam=true it also records the AWS requests of the apply, a second plan and the destroy " +
		"and returns the IAM policies a pipeline needs to plan, apply and destroy the module (actions from the AWS service " +
		"reference). AWS only; for Azure and Google Cloud use tf_test with mock providers."
}
func (SandboxApplyTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Root module directory"},
"vars":{"type":"object","additionalProperties":{"type":"string"}},
"var_files":{"type":"array","items":{"type":"string"}},
"verify":{"type":"array","items":{"type":"string"},"description":"Shell commands run against the emulator after apply (aws CLI is pointed at it)"},
"keep":{"type":"boolean","description":"Keep the resources in the emulator instead of destroying them"},
"iam":{"type":"boolean","description":"Record the AWS requests and return the IAM policies for a plan, an apply and a destroy role"},
"engine":{"type":"string","enum":["aws-emulator","floci","moto","localstack"],"description":"Override the configured emulator"}},
"additionalProperties":false}`)
}
func (SandboxApplyTool) Kind() tools.Kind { return tools.KindExecute }

type sandboxInput struct {
	Dir      string            `json:"dir"`
	Vars     map[string]string `json:"vars"`
	VarFiles []string          `json:"var_files"`
	Verify   []string          `json:"verify"`
	Keep     bool              `json:"keep"`
	Engine   string            `json:"engine"`
	IAM      bool              `json:"iam"`
}

func (t SandboxApplyTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in sandboxInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	abs, _ := env.Resolve(in.Dir)
	engine := in.Engine
	if engine == "" {
		engine = t.E.Cfg.Sandbox.Engine
	}
	a := tools.Action{Tool: "sandbox_apply", Kind: tools.KindExecute, Risk: tools.RiskNormal,
		Summary: "Apply " + env.Rel(abs) + " in the local sandbox (" + engine + ")", Target: env.Rel(abs), RuleHint: "sandbox_apply",
		Reasons: []string{"starts a local emulator in Docker and applies a copy of the module there; no real cloud account is touched"}}
	if t.E.target() == "none" {
		a.Risk = tools.RiskForbidden
		a.Reasons = []string{"the deployment target is none (plan only)"}
	}
	for _, v := range in.Verify {
		a.Preview += "verify: " + v + "\n"
		// Verification commands run in a shell on this machine: they get
		// the shell's checks, as if the agent ran them with bash.
		cmd, _ := json.Marshal(map[string]string{"command": v})
		va, err := tools.BashTool{}.Describe(env, cmd)
		if err != nil {
			return tools.Action{}, fmt.Errorf("verify %q: %w", v, err)
		}
		if va.Risk > a.Risk {
			a.Risk = va.Risk
		}
		for _, r := range va.Reasons {
			a.Reasons = append(a.Reasons, "verify: "+r)
		}
		a.Paths = append(a.Paths, va.Paths...)
		a.Outside = append(a.Outside, va.Outside...)
		for _, reason := range va.Sensitive {
			// terraform output and show read the sandbox copy's state:
			// emulator objects, not the user's state. Secrets from the
			// environment still ask.
			if !strings.HasPrefix(reason, "terraform ") && !strings.HasPrefix(reason, "tofu ") && !strings.HasPrefix(reason, "terragrunt ") {
				a.Sensitive = append(a.Sensitive, reason)
			}
		}
	}
	if a.Risk != tools.RiskForbidden {
		execRisk(&a, abs, "plan", "apply")
	}
	return a, nil
}

func (t SandboxApplyTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in sandboxInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if t.E.target() == "none" {
		return tools.Errorf("the deployment target is none: no applies, not even to the sandbox")
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	dir, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if other := sandbox.Unsupported(m); len(other) > 0 {
		return tools.Errorf("the sandbox emulates AWS only, but this module uses %s. For these providers write terraform tests with mock_provider and run tf_test", strings.Join(other, ", "))
	}
	if len(m.ModuleCalls) == 0 && len(m.Resources) == 0 {
		return tools.Errorf("the module has no resources to apply")
	}
	progress := progressFn(env)
	res, eng, prefix, err := t.E.sandboxDeploy(ctx, env.Root, dir, in.Engine, sandbox.ApplyOptions{
		Vars:        in.Vars,
		VarFiles:    in.VarFiles,
		Keep:        in.Keep,
		Verify:      in.Verify,
		RecordCalls: in.IAM,
	}, progress)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	summary := fmt.Sprintf("sandbox apply on %s: %d resources", eng.Name, len(res.Resources))
	if !res.Applied {
		summary = "sandbox apply failed on " + eng.Name
	}
	content := prefix + res.Summary()
	if in.IAM && res.Applied {
		if roles, err := t.E.RolesFrom(ctx, res.Calls); err != nil {
			content += "\nIAM roles: " + err.Error() + "\n"
		} else {
			content += "\n" + roles.Summary()
		}
	}
	return &tools.Result{Content: env.Limit(content), IsError: !res.Applied, Summary: summary, Display: res}
}

// RolesFrom turns the requests of a sandbox run into IAM roles, with the
// actions the AWS service reference names for each operation.
func (e *Engine) RolesFrom(ctx context.Context, calls []sandbox.APICall) (*sandbox.Roles, error) {
	ref := iamref.New(filepath.Join(e.Home, "cache", "iam-reference"))
	return sandbox.RolesFrom(ctx, calls, ref.AuthorizedBy)
}

// SandboxRoles applies a module in the sandbox with its requests recorded
// and returns the IAM roles a pipeline needs to plan, apply and destroy
// it, with the sandbox result.
func (e *Engine) SandboxRoles(ctx context.Context, root, dir, engineName string, progress func(string)) (*sandbox.Roles, *sandbox.Result, error) {
	res, _, _, err := e.sandboxDeploy(ctx, root, dir, engineName, sandbox.ApplyOptions{RecordCalls: true}, progress)
	if err != nil {
		return nil, nil, err
	}
	if !res.Applied {
		return nil, res, fmt.Errorf("the sandbox apply failed, so the roles would be incomplete: %s", res.Error)
	}
	if !res.Destroyed {
		return nil, res, fmt.Errorf("the sandbox destroy failed, so the destroy role would be incomplete")
	}
	roles, err := e.RolesFrom(ctx, res.Calls)
	return roles, res, err
}

// SandboxTool starts, stops and reports the emulator.
type SandboxTool struct{ E *Engine }

func (SandboxTool) Name() string { return "sandbox" }
func (SandboxTool) Description() string {
	return "Manage the local AWS emulator: op=status (which engine runs, endpoint, account), op=start, op=stop (resources live in memory and are gone afterwards)."
}
func (SandboxTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"op":{"type":"string","enum":["status","start","stop"]},
"engine":{"type":"string","enum":["aws-emulator","floci","moto","localstack"]}},
"required":["op"],"additionalProperties":false}`)
}
func (SandboxTool) Kind() tools.Kind { return tools.KindExecute }
func (t SandboxTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Op string `json:"op"`
	}
	_ = tools.Decode(input, &in)
	risk := tools.RiskNormal
	if in.Op == "status" {
		risk = tools.RiskSafe
	}
	return tools.Action{Tool: "sandbox", Kind: tools.KindExecute, Risk: risk, Summary: "sandbox " + in.Op, RuleHint: "sandbox"}, nil
}

func (t SandboxTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Op     string `json:"op"`
		Engine string `json:"engine"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	switch in.Op {
	case "status", "start", "stop":
	default:
		return tools.Errorf("unknown operation %q: use status, start or stop", in.Op)
	}
	name := in.Engine
	if name == "" {
		name = t.E.Cfg.Sandbox.Engine
	}
	eng, err := sandbox.Resolve(name)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	switch in.Op {
	case "start":
		var inst *sandbox.Instance
		err := sandbox.Exclusive(ctx, eng.Name, func() error {
			var err error
			inst, err = sandbox.Start(ctx, eng, func(s string) { progressFn(env)(s + "\n") })
			return err
		})
		if err != nil {
			return tools.Errorf("%v", err)
		}
		return &tools.Result{Content: fmt.Sprintf("%s runs at %s (account %s).", eng.Name, inst.Endpoint, eng.Account), Summary: eng.Name + " running"}
	case "stop":
		if err := sandbox.Exclusive(ctx, eng.Name, func() error { return sandbox.Stop(ctx, eng) }); err != nil {
			return tools.Errorf("%v", err)
		}
		return &tools.Result{Content: eng.Name + " stopped.", Summary: eng.Name + " stopped"}
	default:
		if !sandbox.DockerAvailable(ctx) {
			return &tools.Result{Content: "Docker is not running, so the sandbox is unavailable.", Summary: "no docker"}
		}
		var b strings.Builder
		for _, n := range sandbox.EngineNames {
			e := sandbox.Engines[n]
			state := "stopped"
			if inst, ok := sandbox.Status(ctx, e); ok {
				state = "running at " + inst.Endpoint
			}
			fmt.Fprintf(&b, "%s: %s (account %s). %s\n", n, state, e.Account, e.Notes)
		}
		fmt.Fprintf(&b, "Configured engine: %s\n", name)
		return &tools.Result{Content: b.String(), Summary: "sandbox status"}
	}
}

// sandboxDeploy starts the engine and applies the module in a copy of the
// project. With the automatic engine choice, a known emulator gap is
// retried once on Floci, which covers what the AWS Emulator lacks; prefix
// then says so.
func (e *Engine) sandboxDeploy(ctx context.Context, root, dir, engineName string, o sandbox.ApplyOptions, progress func(string)) (res *sandbox.Result, eng sandbox.Engine, prefix string, err error) {
	name := engineName
	if name == "" {
		name = e.Cfg.Sandbox.Engine
	}
	eng, err = sandbox.Resolve(name)
	if err != nil {
		return nil, eng, "", err
	}
	if progress == nil {
		progress = func(string) {}
	}
	apply := func(eng sandbox.Engine) (*sandbox.Result, error) {
		var res *sandbox.Result
		err := sandbox.Exclusive(ctx, eng.Name, func() error {
			inst, err := sandbox.Start(ctx, eng, func(s string) { progress(s + "\n") })
			if err != nil {
				return fmt.Errorf("could not start the %s sandbox: %v", eng.Name, err)
			}
			opts := o
			opts.Root = root
			opts.ModuleDir = dir
			opts.WorkDir = filepath.Join(e.Home, "sandbox", sanitize(root))
			opts.Progress = progress
			res = sandbox.Apply(ctx, e.Runner, inst, opts)
			return nil
		})
		return res, err
	}
	res, err = apply(eng)
	if err != nil {
		return nil, eng, "", err
	}
	if !res.Applied && len(res.KnownIssues) > 0 && (name == "" || name == "auto") && eng.Name != "floci" {
		if fl, ferr := sandbox.Resolve("floci"); ferr == nil {
			progress("The " + eng.Name + " hit a known emulator gap; retrying on floci.\n")
			if res2, err2 := apply(fl); err2 == nil {
				prefix = "The " + eng.Name + " could not run this configuration (" + strings.Join(res.KnownIssues, " ") + "), so Terrafy retried on floci.\n\n"
				res, eng = res2, fl
			}
		}
	}
	return res, eng, prefix, nil
}

// Rehearse deploys the base version of root in the sandbox, applies the
// project as it is on top, plans again and destroys everything (see
// sandbox.Rehearse).
func (e *Engine) Rehearse(ctx context.Context, root, dir, baseRoot, engineName string, progress func(string)) (*sandbox.RehearseResult, error) {
	name := engineName
	if name == "" {
		name = e.Cfg.Sandbox.Engine
	}
	eng, err := sandbox.Resolve(name)
	if err != nil {
		return nil, err
	}
	if progress == nil {
		progress = func(string) {}
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, fmt.Errorf("%s is outside the project", dir)
	}
	var res *sandbox.RehearseResult
	err = sandbox.Exclusive(ctx, eng.Name, func() error {
		inst, err := sandbox.Start(ctx, eng, func(s string) { progress(s + "\n") })
		if err != nil {
			return fmt.Errorf("could not start the %s sandbox: %v", eng.Name, err)
		}
		res = sandbox.Rehearse(ctx, e.Runner, inst, sandbox.RehearseOptions{
			BaseRoot: baseRoot, BranchRoot: root, ModuleRel: rel,
			WorkDir:  filepath.Join(e.Home, "sandbox", sanitize(root)),
			Progress: progress,
		})
		return nil
	})
	return res, err
}
