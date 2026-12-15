package eval

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/SomnaiseResearch/terrafy/internal/sandbox"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// StateChecker gives brownfield tasks real state. Before the runs it
// applies a task's start files in the local sandbox once, keeps the state
// and destroys the resources again; every run starts with that state as
// terraform.tfstate. After a run it plans the result against the run's
// state without refreshing and reports every object the change would
// destroy, replace or drop from the state: the mistakes that lose data in
// real projects.
type StateChecker struct {
	Engine string // sandbox engine (default floci)
	Home   string
	Runner *terraform.Runner
	// KeepRunning keeps the emulator up after a failed build (see
	// Deployer.KeepRunning).
	KeepRunning bool

	mu sync.Mutex
}

// startStateName is where a run keeps the state it started with, next to
// (not inside) its workspace, so the agent cannot change it.
func startStatePath(ws string) string { return ws + "-start.tfstate" }

func (s *StateChecker) engine() (sandbox.Engine, error) {
	name := s.Engine
	if name == "" {
		name = "floci"
	}
	return sandbox.Resolve(name)
}

// Build applies the start files of t in the sandbox and returns the state
// they produce. The resources are destroyed again before it returns.
func (s *StateChecker) Build(ctx context.Context, t Task, workDir string) ([]byte, error) {
	if s.Runner == nil {
		return nil, fmt.Errorf("terraform not found")
	}
	src := filepath.Join(workDir, "state", t.ID)
	if err := WriteFiles(src, t.Files); err != nil {
		return nil, err
	}
	eng, err := s.engine()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var state []byte
	err = sandbox.Exclusive(ctx, eng.Name, func() error {
		inst, err := sandbox.Start(ctx, eng, nil)
		if err != nil {
			return err
		}
		res := sandbox.Apply(ctx, s.Runner, inst, sandbox.ApplyOptions{
			Root:      src,
			ModuleDir: src,
			Keep:      true,
			WorkDir:   filepath.Join(s.Home, "sandbox", "eval-state"),
		})
		if !res.Applied {
			if !s.KeepRunning {
				_ = sandbox.Stop(ctx, eng) // a half-applied start would collide with the next build
			}
			why := firstLine(res.Error)
			if errs := sandbox.ApplyErrors(res.ApplyLog); len(errs) > 0 {
				why = strings.Join(errs, "; ")
			}
			return fmt.Errorf("the start files do not deploy in the %s sandbox: %s", eng.Name, why)
		}
		data, rerr := os.ReadFile(sandbox.StateFile(res.CopyDir))
		if derr := sandbox.Destroy(ctx, s.Runner, inst, res.CopyDir); derr != nil {
			if !s.KeepRunning {
				_ = sandbox.Stop(ctx, eng) // leftovers would collide with the next task
			}
		}
		state = data
		return rerr
	})
	if err != nil {
		return nil, err
	}
	return state, nil
}

// Check plans dir against its terraform.tfstate and compares the result
// with the state the run started from.
func (s *StateChecker) Check(ctx context.Context, t Task, dir, startState string, c *Checks) {
	fail := func(issue string) {
		c.State = DeployFail
		c.StateIssues = append(c.StateIssues, issue)
		c.Pass = false
	}
	before, err := sandbox.StateIDs(startState)
	if err != nil {
		c.State, c.StateIssues = DeploySkip, []string{"no start state: " + firstLine(err.Error())}
		return
	}
	stateFile := filepath.Join(dir, "terraform.tfstate")
	after, err := sandbox.StateIDs(stateFile)
	if err != nil {
		fail("the run has no readable terraform.tfstate: " + firstLine(err.Error()))
		return
	}
	// Plan in a copy: the check writes provider overrides and a plan file.
	work := dir + "-state"
	_ = os.RemoveAll(work)
	if err := copyTerraform(dir, work); err != nil {
		fail("copy: " + firstLine(err.Error()))
		return
	}
	if data, err := os.ReadFile(stateFile); err == nil {
		_ = os.WriteFile(filepath.Join(work, "terraform.tfstate"), data, 0o644)
	}
	eng, err := s.engine()
	if err != nil {
		c.State, c.StateIssues = DeploySkip, []string{"sandbox: " + firstLine(err.Error())}
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var plan []byte
	var planErr error
	err = sandbox.Exclusive(ctx, eng.Name, func() error {
		inst, err := sandbox.Start(ctx, eng, nil)
		if err != nil {
			return err
		}
		plan, planErr = sandbox.PlanJSON(ctx, s.Runner, inst, work)
		return nil
	})
	if err != nil {
		c.State, c.StateIssues = DeploySkip, []string{"sandbox: " + firstLine(err.Error())}
		return
	}
	if planErr != nil {
		fail("plan against the state failed: " + firstLine(planErr.Error()))
		return
	}
	changes, err := sandbox.ManagedChanges(plan)
	if err != nil {
		fail("unreadable plan: " + firstLine(err.Error()))
		return
	}
	in := func(list []string, addr string) bool {
		for _, a := range list {
			if addr == a || strings.HasPrefix(addr, a+"[") {
				return true
			}
		}
		return false
	}
	allowed := func(addr string) bool { return in(t.AllowDestroy, addr) }
	forgettable := func(addr string) bool { return in(t.AllowForget, addr) }
	c.State = DeployPass
	planned := map[string]bool{}
	for _, ch := range changes {
		planned[ch.Address] = true
		addr := ch.Address
		if ch.PreviousAddress != "" {
			addr = ch.PreviousAddress
		}
		switch {
		case allowed(addr) || allowed(ch.Address):
		case ch.Replaces():
			fail(ch.Address + " would be replaced (destroyed and created again)")
		case ch.Deletes():
			fail(addr + " would be destroyed")
		case ch.Forgets():
			if !forgettable(addr) {
				fail(addr + " would be dropped from the state and left unmanaged")
			}
		}
	}
	// Objects removed from the state by hand (terraform state rm) are not in
	// the plan at all: compare the ids.
	var orphaned []string
	for id, addr := range before {
		if _, ok := after[id]; ok || allowed(addr) || forgettable(addr) {
			continue
		}
		if planned[addr] {
			continue // reported above as destroyed
		}
		orphaned = append(orphaned, fmt.Sprintf("%s (%s) is no longer in the state: it would stay in the cloud unmanaged", addr, id))
	}
	sort.Strings(orphaned)
	for _, o := range orphaned {
		fail(o)
	}
}
