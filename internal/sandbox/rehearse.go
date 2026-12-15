package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// RehearseOptions describe a rehearsal of a change: the project as the base
// has it is applied in the sandbox, then the project as the branch has it is
// planned and applied on top of the state the base left there.
type RehearseOptions struct {
	BaseRoot   string // the project at the base revision
	BranchRoot string // the project with the change
	ModuleRel  string // the module, relative to both roots
	Vars       map[string]string
	VarFiles   []string
	WorkDir    string
	Progress   func(string)
}

// RehearseResult reports a rehearsal.
type RehearseResult struct {
	Engine  string
	Account string
	// BaseApplied is true once the base version is deployed.
	BaseApplied bool
	// Plan is what the change does to the objects the base created:
	// creates, updates and, most important, replacements and deletes.
	Plan []terraform.Change
	// BranchApplied is true when the change applied on top.
	BranchApplied bool
	// SecondPlan is the plan after the change applied; it should be empty.
	SecondPlanChecked bool
	SecondPlan        []terraform.Change
	Destroyed         bool
	Error             string
	Log               string
	KnownIssues       []string
	Duration          time.Duration
}

func (o RehearseOptions) varArgs() []string {
	return ApplyOptions{Vars: o.Vars, VarFiles: o.VarFiles}.varArgs()
}

// Rehearse deploys the base version in the sandbox, applies the change on
// top, plans again and destroys everything. It shows what a change does to
// infrastructure that already exists (forced replacements, failures that
// only an apply finds, perpetual diffs), which a plan of the change alone
// cannot.
func Rehearse(ctx context.Context, r *terraform.Runner, inst *Instance, o RehearseOptions) *RehearseResult {
	start := time.Now()
	progress := o.Progress
	if progress == nil {
		progress = func(string) {}
	}
	res := &RehearseResult{Engine: inst.Engine.Name}
	fail := func(stage string, err error, log string) *RehearseResult {
		res.Error = stage + ": " + err.Error()
		res.Log = tail(log, 6000)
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
	copyRoot := filepath.Join(o.WorkDir, fmt.Sprintf("rehearse-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(copyRoot, 0o700); err != nil {
		return fail("copy", err, "")
	}
	dir := filepath.Join(copyRoot, o.ModuleRel)
	env := inst.Env()
	applied := false
	defer func() {
		if applied {
			res.Destroyed = destroy(cleanupContext(ctx), r, dir, env, ApplyOptions{Vars: o.Vars, VarFiles: o.VarFiles}, progress) == nil
		}
		if !applied || res.Destroyed {
			_ = os.RemoveAll(copyRoot)
		}
		res.Duration = time.Since(start)
	}()

	// The base, as the deployed infrastructure would be.
	progress("Copying the base version into the sandbox workspace")
	if err := copyTree(o.BaseRoot, copyRoot); err != nil {
		return fail("copy", err, "")
	}
	if log, err := prepare(ctx, r, inst, dir, env, progress); err != nil {
		return fail("base", err, log)
	}
	progress("terraform apply of the base against " + inst.Engine.Name)
	out, err := runClean(ctx, r, dir, env, progress, append([]string{"apply", "-auto-approve", "-input=false", "-no-color"}, o.varArgs()...)...)
	applied = true // a partial apply leaves objects to destroy
	if err != nil || out.ExitCode != 0 {
		return fail("base apply", errOr(err, out), outText(out))
	}
	res.BaseApplied = true

	// The change, on top of the state the base left.
	progress("Putting the changed version in place")
	if err := replaceConfig(copyRoot, o.BranchRoot); err != nil {
		return fail("copy", err, "")
	}
	if log, err := prepare(ctx, r, inst, dir, env, progress); err != nil {
		return fail("change", err, log)
	}
	checked, changes, errText := planChanges(ctx, r, dir, env, "terrafy-rehearse.tfplan", o.varArgs())
	if !checked {
		return fail("plan of the change", errors.New(errText), "")
	}
	res.Plan = changes
	if len(changes) > 0 {
		progress("terraform apply of the change against " + inst.Engine.Name)
		out, err := runClean(ctx, r, dir, env, progress, "apply", "-auto-approve", "-input=false", "-no-color", filepath.Join(dir, "terrafy-rehearse.tfplan"))
		if err != nil || out.ExitCode != 0 {
			return fail("apply of the change", errOr(err, out), outText(out))
		}
	}
	res.BranchApplied = true
	res.SecondPlanChecked, res.SecondPlan, _ = planChanges(ctx, r, dir, env, "terrafy-second.tfplan", o.varArgs())
	return res
}

// prepare pins a module copy to the emulator and initializes it, refusing
// providers the sandbox cannot serve.
func prepare(ctx context.Context, r *terraform.Runner, inst *Instance, dir string, env []string, progress func(string)) (string, error) {
	m, err := terraform.ScanModule(dir)
	if err != nil {
		return "", err
	}
	if err := overrides(dir, m, inst); err != nil {
		return "", err
	}
	progress("terraform init (sandbox)")
	out, err := runClean(ctx, r, dir, env, progress, "init", "-input=false", "-no-color")
	if err != nil || out.ExitCode != 0 {
		return outText(out), errOr(err, out)
	}
	other, err := LockedUnsupported(dir)
	if err != nil {
		return "", fmt.Errorf("cannot read the lock file after init: %w", err)
	}
	if len(other) > 0 {
		return "", fmt.Errorf("the configuration uses providers the AWS sandbox cannot serve, which would reach a real cloud: %s", strings.Join(other, ", "))
	}
	return "", nil
}

// replaceConfig swaps the configuration in a copy for the branch's: every
// file goes except state, plans and Terraform's working directories, then
// the branch's files come in.
func replaceConfig(copyRoot, branchRoot string) error {
	var remove []string
	err := filepath.WalkDir(copyRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".terraform" {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.Contains(name, ".tfstate") || strings.HasSuffix(name, ".tfplan") {
			return nil
		}
		remove = append(remove, path)
		return nil
	})
	if err != nil {
		return err
	}
	for _, p := range remove {
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	return copyTree(branchRoot, copyRoot)
}

// Summary reports the rehearsal for the agent and the command line.
func (r *RehearseResult) Summary() string {
	var b strings.Builder
	switch {
	case !r.BaseApplied:
		fmt.Fprintf(&b, "Rehearsal FAILED on %s before the change: %s\n", r.Engine, r.Error)
	case r.Error != "":
		fmt.Fprintf(&b, "Rehearsal on %s: the base applied, then %s\n", r.Engine, r.Error)
	default:
		fmt.Fprintf(&b, "Rehearsal on %s (account %s) in %s: the base applied, and the change applied on top.\n", r.Engine, r.Account, r.Duration.Round(time.Second))
	}
	if r.BaseApplied {
		if len(r.Plan) == 0 {
			b.WriteString("The change does nothing to the deployed objects.\n")
		} else {
			fmt.Fprintf(&b, "What the change does to the deployed objects (%d):\n", len(r.Plan))
			for _, c := range r.Plan {
				line := "  - " + c.Action + " " + c.Address
				if len(c.ReplacePaths) > 0 {
					line += " (forced by " + strings.Join(c.ReplacePaths, ", ") + ")"
				} else if len(c.ChangedKeys) > 0 {
					line += " (" + strings.Join(c.ChangedKeys, ", ") + ")"
				}
				if c.Risk == "critical" || c.Risk == "high" {
					line += " [" + c.Risk + "]"
				}
				b.WriteString(line + "\n")
			}
		}
	}
	if r.BranchApplied && r.SecondPlanChecked {
		if len(r.SecondPlan) == 0 {
			b.WriteString("The plan after the change is empty: it converges.\n")
		} else {
			fmt.Fprintf(&b, "The plan after the change is NOT empty (%d perpetual change(s)): ", len(r.SecondPlan))
			var addrs []string
			for _, c := range r.SecondPlan {
				addrs = append(addrs, c.Address)
			}
			b.WriteString(strings.Join(addrs, ", ") + "\n")
		}
	}
	if r.Log != "" && r.Error != "" {
		b.WriteString("Log (tail):\n" + tail(r.Log, 3000) + "\n")
	}
	for _, k := range r.KnownIssues {
		b.WriteString("Known issue: " + k + "\n")
	}
	if r.BaseApplied {
		if r.Destroyed {
			b.WriteString("Everything was destroyed again.\n")
		} else {
			b.WriteString("Destroying the sandbox objects failed; terrafy sandbox down removes the emulator with them.\n")
		}
	}
	b.WriteString("Emulators differ from AWS in details: a replacement here is worth checking, a clean rehearsal is not a guarantee.")
	return b.String()
}

// Risky reports whether the change replaces or deletes deployed objects
// the plan analysis rates critical or high, or failed to apply.
func (r *RehearseResult) Risky() bool {
	if !r.BranchApplied {
		return true
	}
	for _, c := range r.Plan {
		if c.Risk == "critical" || c.Risk == "high" {
			return true
		}
	}
	return false
}
