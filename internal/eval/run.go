package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// Options configures an evaluation run.
type Options struct {
	Tasks    []Task
	Variants []string // full (Terrafy) and bare (general coding agent)
	Model    string
	Effort   string
	Runs     int
	Parallel int
	MaxTurns int
	Timeout  time.Duration
	// WorkDir holds one workspace per run.
	WorkDir string
	// Progress receives one line per finished run.
	Progress func(string)
	// DeployEngine, when set, deploys AWS results in that sandbox engine
	// as an extra check (see Deployer).
	DeployEngine string
	// Deployer is set by Run from DeployEngine.
	Deployer *Deployer
	// States checks State tasks; Run sets it and builds their start states.
	States *StateChecker
	starts map[string]*startState
	// Imports checks emulator tasks; Run sets it and deploys their setups.
	Imports *ImportChecker
	setups  map[string]*emulatorSetup
	// External holds other coding agents by variant name (evals/agents.yaml).
	External map[string]External
	versions map[string]string
}

// emulatorSetup is the deployed setup of one emulator task: the
// environment that points a run at the emulator.
type emulatorSetup struct {
	done chan struct{}
	env  []string
	err  string
}

// startState is the start state of one State task, built in the
// background while other tasks already run.
type startState struct {
	done  chan struct{}
	state []byte
	err   string
}

// Run executes every task with every variant and checks the results.
func Run(ctx context.Context, o Options) ([]Result, error) {
	if o.Runs < 1 {
		o.Runs = 1
	}
	if o.Parallel < 1 {
		o.Parallel = 1
	}
	if o.MaxTurns == 0 {
		o.MaxTurns = 80
	}
	if o.Timeout == 0 {
		o.Timeout = 20 * time.Minute
	}
	o.versions = map[string]string{}
	for _, v := range o.Variants {
		if x, ok := o.External[v]; ok {
			o.versions[v] = AgentVersion(ctx, x)
		}
	}
	cfg := config.Defaults()
	bin, _ := terraform.Detect(ctx, cfg.Terraform.Binary)
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		h, _ := os.UserHomeDir()
		home = filepath.Join(h, ".terrafy")
	}
	var runner *terraform.Runner
	if bin != nil {
		runner = &terraform.Runner{Bin: bin, PluginCacheDir: filepath.Join(home, "cache", "plugins"), Timeout: 10 * time.Minute}
	}
	shareProviderCache()
	if o.DeployEngine != "" && runner != nil {
		o.Deployer = &Deployer{Engine: o.DeployEngine, Home: home, Runner: runner}
	}

	if runner != nil {
		prewarm(ctx, runner, o.WorkDir, o.Progress)
	}
	o.States = &StateChecker{Engine: o.DeployEngine, Home: home, Runner: runner}
	// Start states deploy one after another in the background (they share
	// the emulator); runs of other tasks start right away.
	o.starts = map[string]*startState{}
	o.Imports = &ImportChecker{Engine: o.DeployEngine, Home: home, Runner: runner}
	o.setups = map[string]*emulatorSetup{}
	var stateTasks, emulatorTasks []Task
	for _, t := range o.Tasks {
		if t.State {
			o.starts[t.ID] = &startState{done: make(chan struct{})}
			stateTasks = append(stateTasks, t)
		}
		if t.Emulator != nil {
			o.setups[t.ID] = &emulatorSetup{done: make(chan struct{})}
			emulatorTasks = append(emulatorTasks, t)
		}
	}
	if len(emulatorTasks) > 0 {
		// Emulator tasks keep objects in the emulator for the whole round.
		o.States.KeepRunning = true
		if o.Deployer != nil {
			o.Deployer.KeepRunning = true
		}
	}
	// Tear the setups down after the background deployments finished, also
	// when the round was cancelled while one was still running.
	bgDone := make(chan struct{})
	defer func() {
		<-bgDone
		o.Imports.Teardown(context.WithoutCancel(ctx))
	}()
	go func() {
		defer close(bgDone)
		for _, t := range emulatorTasks {
			s := o.setups[t.ID]
			if o.Progress != nil {
				o.Progress("deploying the existing objects of " + t.ID + " in the sandbox")
			}
			env, err := o.Imports.Setup(ctx, t, o.WorkDir)
			if err != nil {
				s.err = "emulator setup: " + err.Error()
			}
			s.env = env
			close(s.done)
		}
		for _, t := range stateTasks {
			s := o.starts[t.ID]
			if o.Progress != nil {
				o.Progress("deploying the start state of " + t.ID + " in the sandbox")
			}
			st, err := o.States.Build(ctx, t, o.WorkDir)
			if err != nil {
				s.err = "state setup: " + err.Error()
			}
			s.state = st
			close(s.done)
		}
	}()

	type job struct {
		task    Task
		variant string
		run     int
	}
	var jobs, stateJobs []job
	for run := 1; run <= o.Runs; run++ {
		for _, t := range o.Tasks {
			for _, v := range o.Variants {
				if t.State || t.Emulator != nil {
					stateJobs = append(stateJobs, job{t, v, run})
				} else {
					jobs = append(jobs, job{t, v, run})
				}
			}
		}
	}
	// State tasks last, so the workers do not wait for their start states.
	jobs = append(jobs, stateJobs...)
	results := make([]Result, len(jobs))
	// Deployments run one at a time (they share the emulator), so they get
	// their own queue: a worker hands its result over and starts the next
	// run instead of waiting for the emulator.
	deployQ := make(chan int, len(jobs))
	var dwg sync.WaitGroup
	if o.Deployer != nil {
		dwg.Add(1)
		go func() {
			defer dwg.Done()
			for i := range deployQ {
				r := &results[i]
				if ctx.Err() != nil || r.Workspace == "" {
					continue
				}
				dir := r.Workspace + "-check"
				if _, err := os.Stat(dir); err != nil {
					continue
				}
				o.Deployer.Check(ctx, jobs[i].task, dir, &r.Checks)
				if o.Progress != nil {
					note := r.Checks.DeployNote
					if len(r.Checks.DeployErrors) > 0 {
						note = r.Checks.DeployErrors[0]
					}
					o.Progress(fmt.Sprintf("%-26s %-5s run %d  deploy=%s %s", r.Task, r.Variant, r.Run, r.Checks.Deploy, firstLine(note)))
				}
			}
		}()
	}
	inOrder(ctx, len(jobs), o.Parallel, func(i int) {
		j := jobs[i]
		results[i] = runOne(ctx, o, j.task, j.variant, j.run, runner)
		if o.Progress != nil {
			r := results[i]
			extra := ""
			if r.Checks.State != "" {
				extra += " state=" + r.Checks.State
			}
			if r.Checks.Import != "" {
				extra += " import=" + r.Checks.Import
			}
			if r.Checks.Deploy != "" {
				extra += " deploy=" + r.Checks.Deploy
			}
			o.Progress(fmt.Sprintf("%-26s %-5s run %d  validate=%-5v intent=%-5v secure=%-5v%s  %3d tools  %4.0fs  $%.4f%s",
				r.Task, r.Variant, r.Run, r.Checks.Validate, r.Checks.Intent, r.Checks.Secure, extra, r.ToolCalls, r.Seconds, r.Cost, errNote(r)))
		}
		if o.Deployer != nil {
			deployQ <- i
		}
	})
	close(deployQ)
	dwg.Wait()
	return results, ctx.Err()
}

func errNote(r Result) string {
	if r.AgentError != "" {
		return "  (" + firstLine(r.AgentError) + ")"
	}
	return ""
}

func runOne(ctx context.Context, o Options, t Task, variant string, run int, runner *terraform.Runner) Result {
	res := Result{Task: t.ID, Cloud: t.Cloud, Kind: t.Kind, Variant: variant, Model: o.Model, Run: run, Tools: map[string]int{}}
	ws := filepath.Join(o.WorkDir, fmt.Sprintf("%s-%s-%d", t.ID, variant, run))
	res.Workspace = ws
	if err := os.MkdirAll(ws, 0o755); err != nil {
		res.AgentError = err.Error()
		return res
	}
	x, external := o.External[variant]
	if !external {
		// A project marker keeps the workspace its own project root.
		_ = os.MkdirAll(filepath.Join(ws, ".terrafy"), 0o755)
	}
	if err := WriteFiles(ws, t.Files); err != nil {
		res.AgentError = err.Error()
		return res
	}
	if t.State {
		start, ok := o.starts[t.ID]
		if !ok {
			res.AgentError = "state setup: no start state"
			return res
		}
		select {
		case <-start.done:
		case <-ctx.Done():
			res.AgentError = ctx.Err().Error()
			return res
		}
		if start.err != "" || start.state == nil {
			res.AgentError = start.err
			if res.AgentError == "" {
				res.AgentError = "state setup: no start state"
			}
			return res
		}
		st := start.state
		if err := os.WriteFile(filepath.Join(ws, "terraform.tfstate"), st, 0o644); err != nil {
			res.AgentError = err.Error()
			return res
		}
		if err := os.WriteFile(startStatePath(ws), st, 0o644); err != nil {
			res.AgentError = err.Error()
			return res
		}
	}

	var extraEnv []string
	if t.Emulator != nil {
		setup, ok := o.setups[t.ID]
		if !ok {
			res.AgentError = "emulator setup: none"
			return res
		}
		select {
		case <-setup.done:
		case <-ctx.Done():
			res.AgentError = ctx.Err().Error()
			return res
		}
		if setup.err != "" {
			res.AgentError = setup.err
			return res
		}
		extraEnv = setup.env
	}

	if external {
		res.Agent = o.versions[variant]
		runExternal(ctx, x, ws, t.Prompt, o.Model, extraEnv, o.Timeout, &res)
	} else if !runTerrafy(ctx, o, t, variant, ws, extraEnv, &res) {
		return res
	}

	// Check a copy, so the agent's .terraform directory and lock file do
	// not hide problems a fresh init would show.
	checkDir := ws + "-check"
	_ = os.RemoveAll(checkDir)
	if err := copyTerraform(ws, checkDir); err == nil {
		res.Checks = Check(ctx, t, checkDir, runner)
		if t.State && o.States != nil {
			o.States.Check(ctx, t, ws, startStatePath(ws), &res.Checks)
		}
		if t.Emulator != nil && o.Imports != nil {
			o.Imports.Check(ctx, t, checkDir, &res.Checks)
		}
	} else {
		res.Checks = Check(ctx, t, ws, runner)
	}
	return res
}

// runTerrafy runs Terrafy (variant full) or the general agent without the
// Terraform engine (bare) on one task in ws. It reports false when the
// agent could not start, so there is nothing to check.
func runTerrafy(ctx context.Context, o Options, t Task, variant, ws string, extraEnv []string, res *Result) bool {
	var mu sync.Mutex
	emit := func(ev agent.Event) {
		mu.Lock()
		defer mu.Unlock()
		switch ev.Kind {
		case agent.EvToolStart:
			res.ToolCalls++
			res.Tools[ev.ToolName]++
		case agent.EvToolEnd:
			if ev.Result != nil && ev.Result.IsError {
				if res.ToolErrors == nil {
					res.ToolErrors, res.ErrorSamples = map[string]int{}, map[string][]string{}
				}
				res.ToolErrors[ev.ToolName]++
				if len(res.ErrorSamples[ev.ToolName]) < 3 {
					res.ErrorSamples[ev.ToolName] = append(res.ErrorSamples[ev.ToolName], errorLine(ev.Result.Content))
				}
			}
		case agent.EvNotice:
			if strings.HasPrefix(ev.Text, "Quality gate") && strings.Contains(ev.Text, "found") {
				res.GateRounds++
			}
		}
	}
	start := time.Now()
	a, err := app.New(ctx, app.Options{
		Cwd:      ws,
		Model:    o.Model,
		Effort:   o.Effort,
		Mode:     "auto",
		Target:   "none",
		Trust:    true,
		MaxTurns: o.MaxTurns,
		Bare:     variant == "bare",
		ExtraEnv: extraEnv,
	}, emit)
	if err != nil {
		res.AgentError = err.Error()
		return false
	}
	runCtx, cancel := context.WithTimeout(ctx, o.Timeout)
	err = a.Agent.Run(runCtx, t.Prompt)
	cancel()
	if err != nil {
		res.AgentError = err.Error()
	}
	usage, cost, _ := a.Agent.Usage()
	requests := a.Agent.Requests()
	a.Close()
	res.Seconds = time.Since(start).Seconds()
	res.Input = usage.InputTokens
	res.Cached = usage.CacheReadTokens
	res.Output = usage.OutputTokens
	res.Cost = cost
	res.Requests = requests
	return true
}

// copyTerraform copies the workspace without .terraform and state.
func copyTerraform(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if d.IsDir() {
			if d.Name() == ".terraform" || d.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if strings.Contains(d.Name(), ".tfstate") || strings.HasSuffix(d.Name(), ".tfplan") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
}

// shareProviderCache lets every init of this process, including the
// agents' own, link providers from the shared plugin cache. Evaluation
// workspaces are throwaway, and without it concurrent runs rewrite cache
// entries while others read them (see terraform.ScratchCacheEnv).
func shareProviderCache() {
	k, v, _ := strings.Cut(terraform.ScratchCacheEnv, "=")
	_ = os.Setenv(k, v)
}

// Rescore checks the workspaces of earlier results again with the current
// checks, without new model runs. Use it after fixing a check.
func Rescore(ctx context.Context, results []Result, tasks []Task, deployEngine string) []Result {
	shareProviderCache()
	byID := map[string]Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	cfg := config.Defaults()
	bin, _ := terraform.Detect(ctx, cfg.Terraform.Binary)
	home := os.Getenv("TERRAFY_HOME")
	if home == "" {
		h, _ := os.UserHomeDir()
		home = filepath.Join(h, ".terrafy")
	}
	var runner *terraform.Runner
	if bin != nil {
		runner = &terraform.Runner{Bin: bin, PluginCacheDir: filepath.Join(home, "cache", "plugins"), Timeout: 10 * time.Minute}
	}
	var deployer *Deployer
	if deployEngine != "" && runner != nil {
		deployer = &Deployer{Engine: deployEngine, Home: home, Runner: runner}
	}
	states := &StateChecker{Engine: deployEngine, Home: home, Runner: runner}
	// Emulator tasks need their objects again: deploy each setup once.
	imports := &ImportChecker{Engine: deployEngine, Home: home, Runner: runner}
	defer imports.Teardown(context.WithoutCancel(ctx))
	setupErr := map[string]string{}
	work, werr := os.MkdirTemp("", "terrafy-rescore-")
	if werr == nil {
		defer os.RemoveAll(work) // setup sources only; the deployed copies live under home
	}
	for _, r := range results {
		t, ok := byID[r.Task]
		if !ok || t.Emulator == nil {
			continue
		}
		if _, done := setupErr[t.ID]; done {
			continue
		}
		setupErr[t.ID] = ""
		if werr != nil {
			setupErr[t.ID] = werr.Error()
			continue
		}
		if _, err := imports.Setup(ctx, t, work); err != nil {
			setupErr[t.ID] = err.Error()
		}
	}
	out := make([]Result, len(results))
	for i, r := range results {
		out[i] = r
		t, ok := byID[r.Task]
		if !ok || r.Workspace == "" {
			continue
		}
		// Check a fresh copy, as after a run: an old check copy may hold a
		// stale .terraform directory.
		dir := r.Workspace + "-check"
		if _, err := os.Stat(r.Workspace); err == nil {
			_ = os.RemoveAll(dir)
			if err := copyTerraform(r.Workspace, dir); err != nil {
				dir = r.Workspace
			}
		} else if _, err := os.Stat(dir); err != nil {
			continue // nothing left to check
		}
		out[i].Checks = Check(ctx, t, dir, runner)
		if t.State {
			states.Check(ctx, t, r.Workspace, startStatePath(r.Workspace), &out[i].Checks)
		}
		if t.Emulator != nil {
			if msg := setupErr[t.ID]; msg != "" {
				out[i].Checks.Import, out[i].Checks.ImportIssues = DeploySkip, []string{"emulator setup: " + firstLine(msg)}
			} else {
				imports.Check(ctx, t, dir, &out[i].Checks)
			}
		}
		if deployer != nil {
			deployer.Check(ctx, t, dir, &out[i].Checks)
		}
	}
	return out
}

// ReadJSONL reads results written by WriteJSONL.
func ReadJSONL(path string) ([]Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []Result
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var r Result
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// prewarmSets are the provider versions agents usually pick. Initializing
// them once, one after another, fills the plugin cache before parallel
// runs; Terraform's plugin cache is not safe for concurrent downloads.
var prewarmSets = []string{
	`aws = { source = "hashicorp/aws", version = "~> 6.0" }
    archive = { source = "hashicorp/archive", version = "~> 2.0" }
    random = { source = "hashicorp/random", version = "~> 3.0" }`,
	`aws = { source = "hashicorp/aws", version = "~> 5.0" }`,
	`azurerm = { source = "hashicorp/azurerm", version = "~> 4.0" }`,
	`azurerm = { source = "hashicorp/azurerm", version = "~> 3.0" }`,
	`google = { source = "hashicorp/google", version = "~> 7.0" }`,
	`google = { source = "hashicorp/google", version = "~> 6.0" }`,
}

func prewarm(ctx context.Context, runner *terraform.Runner, workDir string, progress func(string)) {
	for i, set := range prewarmSets {
		dir := filepath.Join(workDir, fmt.Sprintf(".prewarm-%d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			continue
		}
		src := "terraform {\n  required_providers {\n    " + set + "\n  }\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
			continue
		}
		if progress != nil {
			progress(fmt.Sprintf("prewarming provider cache (%d of %d)", i+1, len(prewarmSets)))
		}
		_, _ = runner.InitScratch(ctx, dir, nil)
	}
}

// errorLine is the first informative line of a tool error, shortened.
func errorLine(s string) string {
	// Results are published: the home directory, which names the person,
	// reads ~.
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		s = strings.ReplaceAll(s, home, "~")
	}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Planning failed.") || line == "plan failed:" {
			continue
		}
		if len(line) > 160 {
			line = line[:157] + "..."
		}
		return line
	}
	return ""
}

// inOrder calls run for 0 to n-1, at most parallel at a time, and starts
// them in index order: a call takes its slot only after every earlier call
// took one. Goroutines that compete for a slot start in no fixed order, and
// then a state task that took a slot early waits for its start state while
// the runs that need none wait for the slot. When ctx ends, no further call
// starts; inOrder returns when the started calls have returned.
func inOrder(ctx context.Context, n, parallel int, run func(i int)) {
	sem := make(chan struct{}, max(parallel, 1))
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			run(i)
		}(i)
	}
	wg.Wait()
}
