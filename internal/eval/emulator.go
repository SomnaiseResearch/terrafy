package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/SomnaiseResearch/terrafy/internal/sandbox"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	tfjson "github.com/hashicorp/terraform-json"
)

// EmulatorSetup makes a task work against objects that exist in the local
// AWS emulator but are not managed by Terraform, as in a real import.
type EmulatorSetup struct {
	// Files are Terraform files applied in the emulator before the runs.
	// Their state is discarded, so the objects exist unmanaged.
	Files map[string]string `yaml:"files" json:"-"`
	// Imports is how many objects a result must import, with no other
	// change in the plan.
	Imports int `yaml:"imports" json:"imports"`
}

// ImportChecker deploys the setup of emulator tasks once, points every run
// at the emulator, and checks a result by planning it against the emulator
// without state: a clean import adopts the objects and changes nothing.
type ImportChecker struct {
	Engine string // sandbox engine (default floci)
	Home   string
	Runner *terraform.Runner

	mu     sync.Mutex
	copies map[string]string // task id -> setup copy (with its state)
}

func (c *ImportChecker) engine() (sandbox.Engine, error) {
	name := c.Engine
	if name == "" {
		name = "floci"
	}
	return sandbox.Resolve(name)
}

// Setup applies the setup files of t in the emulator and returns the
// environment that points a run's tools at it.
func (c *ImportChecker) Setup(ctx context.Context, t Task, workDir string) ([]string, error) {
	if c.Runner == nil {
		return nil, fmt.Errorf("terraform not found")
	}
	src := filepath.Join(workDir, "emulator", t.ID)
	if err := WriteFiles(src, t.Emulator.Files); err != nil {
		return nil, err
	}
	eng, err := c.engine()
	if err != nil {
		return nil, err
	}
	var env []string
	err = sandbox.Exclusive(ctx, eng.Name, func() error {
		inst, err := sandbox.Start(ctx, eng, nil)
		if err != nil {
			return err
		}
		res := sandbox.Apply(ctx, c.Runner, inst, sandbox.ApplyOptions{
			Root:      src,
			ModuleDir: src,
			Keep:      true,
			WorkDir:   filepath.Join(c.Home, "sandbox", "eval-emulator"),
		})
		if !res.Applied {
			why := firstLine(res.Error)
			if errs := sandbox.ApplyErrors(res.ApplyLog); len(errs) > 0 {
				why = strings.Join(errs, "; ")
			}
			if res.CopyDir != "" {
				// Clean up even when the round was cancelled: leftovers
				// would make the next setup fail with "already exists".
				_ = sandbox.Destroy(context.WithoutCancel(ctx), c.Runner, inst, res.CopyDir)
			}
			return fmt.Errorf("the setup files do not deploy in the %s sandbox: %s", eng.Name, why)
		}
		c.mu.Lock()
		if c.copies == nil {
			c.copies = map[string]string{}
		}
		c.copies[t.ID] = res.CopyDir
		c.mu.Unlock()
		env = inst.ClientEnv()
		return nil
	})
	return env, err
}

// Check plans dir (a result copy) against the emulator without state.
func (c *ImportChecker) Check(ctx context.Context, t Task, dir string, checks *Checks) {
	fail := func(issue string) {
		checks.Import = DeployFail
		checks.ImportIssues = append(checks.ImportIssues, issue)
		checks.Pass = false
	}
	c.mu.Lock()
	setup := c.copies[t.ID]
	c.mu.Unlock()
	if setup == "" {
		checks.Import, checks.ImportIssues = DeploySkip, []string{"no emulator setup"}
		return
	}
	work := dir + "-import"
	_ = os.RemoveAll(work)
	defer os.RemoveAll(work) // a throwaway copy with its own .terraform
	if err := copyTerraform(dir, work); err != nil {
		fail("copy: " + firstLine(err.Error()))
		return
	}
	eng, err := c.engine()
	if err != nil {
		checks.Import, checks.ImportIssues = DeploySkip, []string{"sandbox: " + firstLine(err.Error())}
		return
	}
	var plan []byte
	var planErr error
	err = sandbox.Exclusive(ctx, eng.Name, func() error {
		inst, err := sandbox.Start(ctx, eng, nil)
		if err != nil {
			return err
		}
		// The emulator may have restarted since the setup (other checks
		// restart it after failures): make sure the objects exist.
		if err := sandbox.Reapply(ctx, c.Runner, inst, setup); err != nil {
			return fmt.Errorf("setup: %w", err)
		}
		plan, planErr = sandbox.ImportPlanJSON(ctx, c.Runner, inst, work)
		if planErr != nil && transportRE.MatchString(planErr.Error()) {
			// The emulator dropped a connection: one more try, not a failure.
			plan, planErr = sandbox.ImportPlanJSON(ctx, c.Runner, inst, work)
		}
		return nil
	})
	if err != nil {
		checks.Import, checks.ImportIssues = DeploySkip, []string{"sandbox: " + firstLine(err.Error())}
		return
	}
	if planErr != nil {
		fail("plan against the existing objects failed: " + firstLine(planErr.Error()))
		return
	}
	var p tfjson.Plan
	if err := json.Unmarshal(plan, &p); err != nil {
		fail("unreadable plan: " + firstLine(err.Error()))
		return
	}
	a := terraform.Analyze(&p)
	checks.Import = DeployPass
	if a.Import < t.Emulator.Imports {
		fail(fmt.Sprintf("the plan imports %d object(s), the task needs %d", a.Import, t.Emulator.Imports))
	}
	var changed []string
	for _, ch := range a.Changes {
		if ch.Action == "read" || ch.Action == "no-op" {
			continue // a clean import, or a move without changes
		}
		what := ch.Action
		if len(ch.ChangedKeys) > 0 {
			what += " (" + strings.Join(trimList(ch.ChangedKeys, 4), ", ") + ")"
		}
		changed = append(changed, ch.Address+" would "+what)
	}
	sort.Strings(changed)
	for _, x := range trimList(changed, 6) {
		fail(x)
	}
}

// Teardown destroys the setup objects of every task.
func (c *ImportChecker) Teardown(ctx context.Context) {
	c.mu.Lock()
	copies := c.copies
	c.copies = nil
	c.mu.Unlock()
	if len(copies) == 0 {
		return
	}
	eng, err := c.engine()
	if err != nil {
		return
	}
	_ = sandbox.Exclusive(ctx, eng.Name, func() error {
		inst, err := sandbox.Start(ctx, eng, nil)
		if err != nil {
			return err
		}
		for _, dir := range copies {
			_ = sandbox.Destroy(ctx, c.Runner, inst, dir)
		}
		return nil
	})
}

// transportRE matches errors of the connection to the emulator, not of the
// configuration.
var transportRE = regexp.MustCompile(`(?i)connection refused|connection reset|EOF|i/o timeout|StatusCode: 0|request canceled`)
