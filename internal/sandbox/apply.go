package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"encoding/json"
	"github.com/SomnaiseResearch/terrafy/internal/policy"
	"github.com/SomnaiseResearch/terrafy/internal/proc"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	tfjson "github.com/hashicorp/terraform-json"
)

// ApplyOptions configure one sandbox apply.
type ApplyOptions struct {
	Root      string // project root to copy
	ModuleDir string // absolute module directory inside Root
	Vars      map[string]string
	VarFiles  []string
	Keep      bool // keep resources (skip destroy)
	Verify    []string
	WorkDir   string // where the copy goes
	Progress  func(string)
	// RecordCalls records the AWS API requests of the apply, the second
	// plan and the destroy (Result.Calls), from the provider's debug log.
	RecordCalls bool
}

// Result reports what happened.
type Result struct {
	Engine      string
	Account     string
	Applied     bool
	Destroyed   bool
	Resources   []string
	Outputs     string
	ApplyLog    string
	VerifyLog   string
	Error       string
	KnownIssues []string
	Duration    time.Duration
	CopyDir     string
	// SecondPlan is the plan right after the apply: it should change
	// nothing. Changes there are perpetual diffs (an argument the provider
	// normalizes, two resources managing the same rules) that every later
	// plan shows again. SecondPlanChecked is false when it could not run.
	SecondPlanChecked bool
	SecondPlan        []terraform.Change
	SecondPlanError   string
	// Calls are the AWS API requests the provider made, one per service,
	// operation and phase, when the options asked for them.
	Calls []APICall `json:",omitempty"`
	// Cleaned are leftovers of earlier runs under this configuration's
	// names, removed before the apply so it does not fail with "already
	// exists"; Kept are such names another run kept on purpose.
	Cleaned []string `json:",omitempty"`
	Kept    []string `json:",omitempty"`
	// StateLeft are objects the destroy left in the run's state; Swept
	// are objects of the run still in the emulator after the destroy (some
	// made beside Terraform, such as a Lambda's log group), removed; Stuck
	// those that could not be removed.
	StateLeft []string `json:",omitempty"`
	Swept     []string `json:",omitempty"`
	Stuck     []string `json:",omitempty"`
}

var skipCopy = map[string]bool{".terraform": true, ".git": true, ".terrafy": true, "node_modules": true, ".terragrunt-cache": true}

// copyTree copies the project into dst, skipping state, caches and VCS data.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(src, path)
		if d.IsDir() {
			if path != src && skipCopy[d.Name()] {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		name := d.Name()
		// State, plans and .env files hold secrets the sandbox never needs.
		if strings.Contains(name, ".tfstate") || strings.HasSuffix(name, ".tfplan") || d.Type()&fs.ModeSymlink != 0 ||
			name == ".env" || strings.HasPrefix(name, ".env.") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 50<<20 {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer in.Close()
		// The file keeps its mode: scripts stay executable.
		out, err := os.OpenFile(filepath.Join(dst, rel), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
}

// overrides writes provider and backend settings that pin the copy to the
// emulator: allowed_account_ids makes the AWS provider refuse any other account.
func overrides(dir string, m *terraform.Module, inst *Instance) error {
	var providerBlock = func(alias string) string {
		var b strings.Builder
		b.WriteString("provider \"aws\" {\n")
		if alias != "" {
			fmt.Fprintf(&b, "  alias = %q\n", alias)
		}
		fmt.Fprintf(&b, "  allowed_account_ids = [%q]\n", inst.Engine.Account)
		b.WriteString("  s3_use_path_style   = true\n")
		if inst.Engine.Name != "aws-emulator" {
			b.WriteString("  skip_credentials_validation = true\n  skip_requesting_account_id  = false\n")
		}
		b.WriteString("}\n")
		return b.String()
	}
	var override, extra strings.Builder
	override.WriteString("# Written by Terrafy for the local sandbox. Never applies to a real account.\n")
	if m.Backend != "" {
		override.WriteString("terraform {\n  backend \"local\" {\n    path = \"terrafy-sandbox.tfstate\"\n  }\n}\n")
	}
	hasDefault := false
	for _, p := range m.ProviderConfigs {
		if p == "aws" {
			hasDefault = true
			override.WriteString(providerBlock(""))
		} else if strings.HasPrefix(p, "aws.") {
			override.WriteString(providerBlock(strings.TrimPrefix(p, "aws.")))
		}
	}
	if !hasDefault {
		extra.WriteString("# Written by Terrafy for the local sandbox.\n" + providerBlock(""))
	}
	if err := os.WriteFile(filepath.Join(dir, "zz_terrafy_sandbox_override.tf"), []byte(override.String()), 0o644); err != nil {
		return err
	}
	if extra.Len() > 0 {
		return os.WriteFile(filepath.Join(dir, "zz_terrafy_sandbox_provider.tf"), []byte(extra.String()), 0o644)
	}
	return nil
}

var knownIssues = []struct {
	re   *regexp.Regexp
	note string
}{
	{regexp.MustCompile(`(?i)000000000000\.127\.0\.0\.1|s3-control|S3 Control`), "AWS Emulator issue 56: aws_s3_bucket fails with hashicorp/aws >= 6.23.0 (S3 Control tag API). Floci supports it (moto does not implement S3 Control tags)."},
	{regexp.MustCompile(`(?i)RevokeSecurityGroupEgress`), "AWS Emulator issue 46: aws_security_group fails on the default egress rule. Try another engine: floci or moto."},
	{regexp.MustCompile(`(?i)not implemented|NotImplemented|InvalidAction|Unknown(Operation|Action)`), "The emulator does not implement an API this configuration uses; this is an emulator gap, not necessarily a bug in the code."},
	{regexp.MustCompile(`(?i)request cancell?ed|context deadline exceeded`), "The emulator did not finish in time; this says nothing about the configuration."},
}

// Apply copies the project, applies the module against the emulator,
// collects outputs and destroys everything again.
func Apply(ctx context.Context, r *terraform.Runner, inst *Instance, o ApplyOptions) *Result {
	start := time.Now()
	progress := o.Progress
	if progress == nil {
		progress = func(string) {}
	}
	res := &Result{Engine: inst.Engine.Name}
	fail := func(stage string, err error, log string) *Result {
		res.Error = stage + ": " + err.Error()
		if log != "" {
			res.ApplyLog = log
		}
		for _, k := range knownIssues {
			if k.re.MatchString(log + err.Error()) {
				res.KnownIssues = append(res.KnownIssues, k.note)
			}
		}
		res.Duration = time.Since(start)
		return res
	}
	account, err := inst.VerifyIdentity(ctx)
	if err != nil {
		return fail("identity", err, "")
	}
	res.Account = account
	rel, err := filepath.Rel(o.Root, o.ModuleDir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fail("copy", fmt.Errorf("module %s is outside the project", o.ModuleDir), "")
	}
	copyRoot := filepath.Join(o.WorkDir, fmt.Sprintf("run-%d", time.Now().UnixNano()))
	res.CopyDir = copyRoot
	// The copy goes away unless it holds the state of objects still in
	// the emulator (kept on purpose, or a destroy that failed).
	cleaned := true
	defer func() {
		if !o.Keep && cleaned {
			_ = os.RemoveAll(copyRoot)
			res.CopyDir = ""
		}
	}()
	progress("Copying the project into the sandbox workspace")
	if err := os.MkdirAll(copyRoot, 0o700); err != nil {
		return fail("copy", err, "")
	}
	if err := copyTree(o.Root, copyRoot); err != nil {
		return fail("copy", err, "")
	}
	dir := filepath.Join(copyRoot, rel)
	m, err := terraform.ScanModule(dir)
	if err != nil {
		return fail("scan", err, "")
	}
	if err := overrides(dir, m, inst); err != nil {
		return fail("override", err, "")
	}
	env := inst.Env()
	progress("terraform init (sandbox)")
	out, err := runClean(ctx, r, dir, env, progress, "init", "-input=false", "-no-color")
	if err != nil || out.ExitCode != 0 {
		return fail("init", errOr(err, out), outText(out))
	}
	// Modules from registries and git bring their own providers, which
	// only the lock file names; any of them but AWS and the helpers would
	// run against a real cloud.
	other, err := LockedUnsupported(dir)
	if err != nil {
		return fail("providers", fmt.Errorf("cannot read the lock file after init: %w", err), "")
	}
	if len(other) > 0 {
		return fail("providers", fmt.Errorf("the configuration uses providers the AWS sandbox cannot serve, which would reach a real cloud: %s", strings.Join(other, ", ")), "")
	}
	// Leftovers of earlier runs under the names this configuration gives
	// make the apply fail with "already exists": remove them first, unless
	// a run kept them on purpose.
	planned := namesOf(configNames(dir, o))
	kept := keptNames(ctx, r.Bin.Path, o.WorkDir, env, copyRoot)
	for _, n := range planned {
		if kept[n] {
			res.Kept = append(res.Kept, n.String())
		}
	}
	if len(planned) > 0 {
		progress("Clearing leftovers of earlier sandbox runs")
		res.Cleaned, res.Stuck = sweep(ctx, env, planned, kept)
	}
	// With RecordCalls, each command logs its requests to its own file in
	// the copy, read before the copy goes.
	envFor := func(stage string) []string {
		if !o.RecordCalls {
			return env
		}
		return callsEnv(env, filepath.Join(copyRoot, "calls-"+stage+".log"))
	}
	defer func() {
		if o.RecordCalls {
			var calls []APICall
			for _, stage := range []string{"apply", "plan", "destroy"} {
				calls = append(calls, readCalls(filepath.Join(copyRoot, "calls-"+stage+".log"), stage)...)
			}
			res.Calls = uniqueCalls(calls)
		}
	}()
	args := append([]string{"apply", "-auto-approve", "-input=false", "-no-color"}, o.varArgs()...)
	progress("terraform apply against " + inst.Engine.Name)
	out, err = runClean(ctx, r, dir, envFor("apply"), progress, args...)
	res.ApplyLog = tail(outText(out), 6000)
	if err != nil || out.ExitCode != 0 {
		// A partial apply leaves objects: destroy them even when the run
		// was cancelled or timed out.
		names := stateNames(cleanupContext(ctx), r.Bin.Path, dir, env)
		cleaned = destroy(cleanupContext(ctx), r, dir, envFor("destroy"), o, progress) == nil
		res.afterDestroy(cleanupContext(ctx), r, dir, env, names, kept)
		return fail("apply", errOr(err, out), outText(out))
	}
	res.Applied = true
	if out, err := runClean(ctx, r, dir, env, nil, "state", "list"); err == nil {
		res.Resources = strings.Fields(out.Stdout)
	}
	if out, err := runClean(ctx, r, dir, env, nil, "output", "-no-color"); err == nil && !strings.Contains(out.Stdout, "No outputs found") {
		res.Outputs = strings.TrimSpace(out.Stdout)
	}
	for _, v := range o.Verify {
		vout := shell(ctx, dir, env, v)
		res.VerifyLog += "$ " + v + "\n" + vout + "\n"
	}
	progress("terraform plan again: the apply should leave nothing to change")
	res.secondPlan(ctx, r, dir, envFor("plan"), o)
	if !o.Keep {
		names := stateNames(cleanupContext(ctx), r.Bin.Path, dir, env)
		res.Destroyed = destroy(cleanupContext(ctx), r, dir, envFor("destroy"), o, progress) == nil
		cleaned = res.Destroyed
		res.afterDestroy(cleanupContext(ctx), r, dir, env, names, kept)
	}
	res.Duration = time.Since(start)
	return res
}

// afterDestroy reports what a destroy left: objects still in the run's
// state, and objects of the run still in the emulator (some made beside
// Terraform, such as a Lambda's log group), which it removes.
func (res *Result) afterDestroy(ctx context.Context, r *terraform.Runner, dir string, env []string, names map[string][]string, kept map[named]bool) {
	if out, err := runClean(ctx, r, dir, env, nil, "state", "list"); err == nil {
		res.StateLeft = strings.Fields(out.Stdout)
	}
	swept, stuck := sweep(ctx, env, namesOf(names), kept)
	res.Swept = swept
	res.Stuck = append(res.Stuck, stuck...)
}

// configNames are the names a configuration gives the objects whose
// leftovers collide, worked out with the run's variable values.
func configNames(dir string, o ApplyOptions) map[string][]string {
	values, _ := terraform.VariableValues(dir, o.VarFiles)
	if values == nil {
		values = map[string]string{}
	}
	for k, v := range o.Vars {
		values[k] = strconv.Quote(v)
	}
	in, err := policy.FromConfigWithValues(dir, values)
	if err != nil {
		return nil
	}
	out := map[string][]string{}
	for _, r := range in.Resources {
		attr, ok := nameAttr[r.Type]
		if !ok || r.Mode != "managed" {
			continue
		}
		if v, ok := r.Values[attr].(string); ok && v != "" {
			out[r.Type] = append(out[r.Type], v)
		}
	}
	return out
}

// cleanupContext outlives a cancelled run for up to three minutes, long
// enough to destroy what an apply created in the emulator.
func cleanupContext(ctx context.Context) context.Context {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	context.AfterFunc(c, cancel)
	return c
}

func destroy(ctx context.Context, r *terraform.Runner, dir string, env []string, o ApplyOptions, progress func(string)) error {
	progress("terraform destroy (sandbox)")
	args := []string{"destroy", "-auto-approve", "-input=false", "-no-color"}
	for k, v := range o.Vars {
		args = append(args, "-var="+k+"="+v)
	}
	for _, f := range o.VarFiles {
		args = append(args, "-var-file="+f)
	}
	out, err := runClean(ctx, r, dir, env, progress, args...)
	if err != nil {
		return err
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("destroy failed")
	}
	return nil
}

func errOr(err error, out *terraform.Output) error {
	if err != nil {
		return err
	}
	if out != nil {
		return fmt.Errorf("exit code %d", out.ExitCode)
	}
	return fmt.Errorf("failed")
}

func outText(o *terraform.Output) string {
	if o == nil {
		return ""
	}
	return o.Combined()
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// Summary renders the result for a model.
func (r *Result) Summary() string {
	var b strings.Builder
	switch {
	case r.Applied:
		fmt.Fprintf(&b, "Sandbox apply succeeded on %s (account %s) in %s: %d resources created.\n", r.Engine, r.Account, r.Duration.Round(time.Second), len(r.Resources))
	default:
		fmt.Fprintf(&b, "Sandbox apply FAILED on %s: %s\n", r.Engine, r.Error)
	}
	if len(r.Resources) > 0 {
		b.WriteString("Resources: " + strings.Join(r.Resources, ", ") + "\n")
	}
	if r.Outputs != "" {
		b.WriteString("Outputs:\n" + r.Outputs + "\n")
	}
	if r.VerifyLog != "" {
		b.WriteString("Verification:\n" + r.VerifyLog)
	}
	if !r.Applied && r.ApplyLog != "" {
		b.WriteString("\nApply log (tail):\n" + tail(r.ApplyLog, 4000) + "\n")
	}
	for _, k := range r.KnownIssues {
		b.WriteString("Known issue: " + k + "\n")
	}
	b.WriteString(r.secondPlanText())
	if len(r.Cleaned) > 0 {
		b.WriteString("Removed leftovers of earlier sandbox runs under this configuration's names before the apply: " + strings.Join(r.Cleaned, ", ") + "\n")
	}
	if len(r.Kept) > 0 {
		b.WriteString("Kept by an earlier run (keep=true), so the apply collides with them: " + strings.Join(r.Kept, ", ") + ". Destroy that run's objects first.\n")
	}
	if r.Applied {
		if r.Destroyed {
			b.WriteString("All sandbox resources were destroyed again.\n")
		} else {
			b.WriteString("Resources were kept in the sandbox (keep=true or destroy failed).\n")
		}
	}
	if len(r.StateLeft) > 0 {
		b.WriteString("Destroy report: still in the run's state: " + strings.Join(r.StateLeft, ", ") + "\n")
	}
	if len(r.Swept) > 0 {
		b.WriteString("Destroy report: still in the emulator after the destroy, now removed: " + strings.Join(r.Swept, ", ") + " (made beside Terraform, for example a Lambda's log group on its first invocation; declare it in the code to manage it).\n")
	}
	if len(r.Stuck) > 0 {
		b.WriteString("Could not remove from the emulator: " + strings.Join(r.Stuck, ", ") + "\n")
	}
	b.WriteString("Emulators differ from AWS in details; a sandbox apply proves the configuration is deployable in principle, not that AWS accepts every setting.")
	return b.String()
}

// runClean runs terraform with exactly the given environment (plus the
// automation variables), never the user's own: real AWS credentials must
// not reach a sandbox run.
func runClean(ctx context.Context, r *terraform.Runner, dir string, env []string, progress func(string), args ...string) (*terraform.Output, error) {
	if r == nil || r.Bin == nil {
		return nil, terraform.ErrNotFound
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, r.Bin.Path, args...)
	cmd.Dir = dir
	// SIGINT first: Terraform writes the sandbox state before it exits, so
	// a cancelled apply can still be destroyed.
	proc.Terraform(cmd)
	full := append([]string{}, env...)
	full = append(full, "TF_IN_AUTOMATION=1", "TF_INPUT=0", "CHECKPOINT_DISABLE=1", "NO_COLOR=1")
	if r.PluginCacheDir != "" {
		// Sandbox runs work in throwaway copies of the project.
		full = append(full, "TF_PLUGIN_CACHE_DIR="+r.PluginCacheDir, terraform.ScratchCacheEnv)
	}
	cmd.Env = full
	var stdout, stderr bytes.Buffer
	if progress != nil {
		cmd.Stdout = io.MultiWriter(&stdout, lineFunc(progress))
		cmd.Stderr = io.MultiWriter(&stderr, lineFunc(progress))
	} else {
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
	}
	start := time.Now()
	err := cmd.Run()
	out := &terraform.Output{Args: args, Stdout: stdout.String(), Stderr: stderr.String(), Duration: time.Since(start)}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			out.ExitCode = ee.ExitCode()
			return out, nil
		}
		return out, err
	}
	return out, nil
}

type lineFunc func(string)

func (f lineFunc) Write(p []byte) (int, error) {
	f(string(p))
	return len(p), nil
}

// shell runs a verification command against the emulator.
func shell(ctx context.Context, dir string, env []string, command string) string {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "/bin/sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = append(env, "AWS_PAGER=", "PAGER=cat")
	proc.Group(cmd)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		text += "\n[" + err.Error() + "]"
	}
	return tail(text, 3000)
}

// varArgs are the -var and -var-file arguments of a run, in a fixed order.
func (o ApplyOptions) varArgs() []string {
	keys := make([]string, 0, len(o.Vars))
	for k := range o.Vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var args []string
	for _, k := range keys {
		args = append(args, "-var="+k+"="+o.Vars[k])
	}
	for _, f := range o.VarFiles {
		args = append(args, "-var-file="+f)
	}
	return args
}

// secondPlan plans the applied configuration again. A configuration that
// converged plans no changes (exit code 0); exit code 2 means something
// changes on every run.
func (res *Result) secondPlan(ctx context.Context, r *terraform.Runner, dir string, env []string, o ApplyOptions) {
	res.SecondPlanChecked, res.SecondPlan, res.SecondPlanError = planChanges(ctx, r, dir, env, "terrafy-second.tfplan", o.varArgs())
}

// planChanges plans dir and returns the changes the plan makes (no-op and
// read left out); checked is false when the plan could not run.
func planChanges(ctx context.Context, r *terraform.Runner, dir string, env []string, name string, varArgs []string) (checked bool, changes []terraform.Change, errText string) {
	planFile := filepath.Join(dir, name)
	args := append([]string{"plan", "-detailed-exitcode", "-input=false", "-no-color", "-out=" + planFile}, varArgs...)
	out, err := runClean(ctx, r, dir, env, nil, args...)
	switch {
	case err != nil:
		return false, nil, err.Error()
	case out.ExitCode == 0:
		return true, nil, ""
	case out.ExitCode != 2:
		return false, nil, firstNonEmpty(tail(strings.TrimSpace(out.Stderr), 2000), "terraform plan failed")
	}
	show, err := runClean(ctx, r, dir, env, nil, "show", "-json", "-no-color", planFile)
	if err != nil || show.ExitCode != 0 {
		return false, nil, "the plan has changes, but terraform show could not read them"
	}
	var plan tfjson.Plan
	if err := json.Unmarshal([]byte(show.Stdout), &plan); err != nil {
		return false, nil, "the plan has changes, but its JSON could not be read: " + err.Error()
	}
	for _, c := range terraform.Analyze(&plan).Changes {
		if c.Action != "no-op" && c.Action != "read" {
			changes = append(changes, c)
		}
	}
	return true, changes, ""
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// secondPlanText reports the plan after the apply for the agent.
func (r *Result) secondPlanText() string {
	switch {
	case !r.Applied:
		return ""
	case r.SecondPlanError != "":
		return "Second plan after the apply could not run: " + r.SecondPlanError + "\n"
	case !r.SecondPlanChecked:
		return ""
	case len(r.SecondPlan) == 0:
		return "Second plan after the apply: no changes, the configuration converges.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Second plan after the apply is NOT empty: %d change(s) every plan would show again (a perpetual diff):\n", len(r.SecondPlan))
	for _, c := range r.SecondPlan {
		line := "  - " + c.Address + " (" + c.Action
		if len(c.ChangedKeys) > 0 {
			line += ": " + strings.Join(c.ChangedKeys, ", ")
		}
		b.WriteString(line + ")\n")
	}
	b.WriteString("Find the cause instead of ignoring it: a value the provider normalizes (write it the way the provider returns it), " +
		"two resources managing the same thing (inline rules next to separate rule resources), or a value computed anew on every run (timestamp(), uuid()). " +
		"ignore_changes is only right for attributes something outside Terraform owns. The emulator can also normalize differently from AWS; say so when that is the likely cause.\n")
	return b.String()
}
