package eval

import (
	"context"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SomnaiseResearch/terrafy/internal/sandbox"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// Deployer applies the results of AWS tasks in the local sandbox and
// destroys them again. It finds what only an apply shows: names AWS
// rejects, conflicting settings, missing dependencies. Deployments run one
// at a time, because runs of the same task create resources with the same
// names.
type Deployer struct {
	Engine string // sandbox engine (default floci)
	Home   string
	Runner *terraform.Runner
	// KeepRunning keeps the emulator up after a failed deployment, because
	// emulator tasks of the same round use its objects.
	KeepRunning bool

	mu sync.Mutex
}

// Deploy outcomes in Checks.Deploy.
const (
	DeployPass = "pass"
	DeployFail = "fail"
	DeploySkip = "skip" // the check does not apply (not AWS, local programs, ...)
	DeployGap  = "gap"  // the emulator cannot run part of it: inconclusive
)

// Check deploys every root module of the task in dir.
func (d *Deployer) Check(ctx context.Context, t Task, dir string, c *Checks) {
	if t.Cloud != "aws" {
		c.Deploy, c.DeployNote = DeploySkip, "not an AWS task"
		return
	}
	if d.Runner == nil {
		c.Deploy, c.DeployNote = DeploySkip, "terraform not found"
		return
	}
	roots := []string{dir}
	if len(t.ValidateDirs) > 0 {
		roots = nil
		for _, v := range t.ValidateDirs {
			roots = append(roots, filepath.Join(dir, filepath.FromSlash(v)))
		}
	}
	for _, root := range roots {
		m, err := terraform.ScanModule(root)
		if err != nil {
			c.Deploy, c.DeployNote = DeployFail, "scan: "+firstLine(err.Error())
			return
		}
		if other := sandbox.Unsupported(m); len(other) > 0 {
			c.Deploy, c.DeployNote = DeploySkip, "uses "+strings.Join(other, ", ")
			return
		}
		if missing := sandbox.MissingVariables(root, m); len(missing) > 0 {
			c.Deploy, c.DeployNote = DeploySkip, "required variables without values: "+strings.Join(missing, ", ")
			return
		}
		if m.Imports > 0 {
			c.Deploy, c.DeployNote = DeploySkip, "imports objects that do not exist in the sandbox"
			return
		}
		for _, x := range terraform.ExecConstructs(root) {
			if x.Phase == "apply" || x.Phase == "plan" {
				c.Deploy, c.DeployNote = DeploySkip, "runs local programs ("+x.String()+")"
				return
			}
		}
	}
	name := d.Engine
	if name == "" {
		name = "floci"
	}
	eng, err := sandbox.Resolve(name)
	if err != nil {
		c.Deploy, c.DeployNote = DeploySkip, err.Error()
		return
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	c.Deploy = DeployPass
	for _, root := range roots {
		var res *sandbox.Result
		err := sandbox.Exclusive(ctx, eng.Name, func() error {
			inst, err := sandbox.Start(ctx, eng, nil)
			if err != nil {
				return err
			}
			res = sandbox.Apply(ctx, d.Runner, inst, sandbox.ApplyOptions{
				Root:      dir,
				ModuleDir: root,
				WorkDir:   filepath.Join(d.Home, "sandbox", "eval"),
			})
			if !res.Applied || !res.Destroyed {
				// A failed apply or destroy can leave objects behind that
				// would collide with the next run of the task: start fresh,
				// unless emulator tasks need the objects they deployed.
				if !d.KeepRunning {
					_ = sandbox.Stop(ctx, eng)
				}
			}
			return nil
		})
		if err != nil {
			c.Deploy, c.DeployNote = DeploySkip, "sandbox: "+firstLine(err.Error())
			return
		}
		rel, _ := filepath.Rel(dir, root)
		prefix := ""
		if rel != "." {
			prefix = filepath.ToSlash(rel) + ": "
		}
		switch {
		case res.Applied:
			c.DeployResources += len(res.Resources)
		case len(res.KnownIssues) > 0:
			c.Deploy, c.DeployNote = DeployGap, prefix+strings.Join(res.KnownIssues, " ")
			return
		default:
			c.Deploy = DeployFail
			errs := sandbox.ApplyErrors(res.ApplyLog)
			if len(errs) == 0 {
				errs = []string{firstLine(res.Error)}
			}
			for _, e := range errs {
				c.DeployErrors = append(c.DeployErrors, prefix+e)
			}
			return
		}
	}
}
