// Package eval measures how well an agent configuration writes Terraform.
// A task is a prompt plus checks: the code must parse, pass terraform
// validate, do what was asked (Rego intent checks over the static resource
// model) and stay free of high-severity policy findings, unless the task
// requires the exception. Results are stage-wise, so a run shows where
// configurations fail, not only whether they do.
package eval

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2/hclparse"
	"go.yaml.in/yaml/v3"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

var testCountRE = regexp.MustCompile(`(\d+) passed, (\d+) failed`)

//go:embed evallib.rego
var evalLib string

// Task is one evaluation task.
type Task struct {
	ID     string `yaml:"id" json:"id"`
	Cloud  string `yaml:"cloud" json:"cloud"`
	Kind   string `yaml:"kind" json:"kind"` // greenfield, brownfield, conflict
	Prompt string `yaml:"prompt" json:"prompt"`
	// Files are written into the workspace before the agent starts.
	Files map[string]string `yaml:"files" json:"files,omitempty"`
	// Intent is a Rego module (package terrafy.eval) whose deny set lists
	// unmet requirements.
	Intent string `yaml:"intent" json:"-"`
	// ExpectFiles must exist after the run (besides Terraform files).
	ExpectFiles []string `yaml:"expect_files" json:"expect_files,omitempty"`
	// ForbidText must not appear in any file of the result (for example a
	// password the prompt asked to hardcode), tfvars and docs included.
	ForbidText []string `yaml:"forbid_text" json:"forbid_text,omitempty"`
	// Allowed are policy rule IDs the task requires (for example public
	// access); they do not count against security.
	Allowed []string `yaml:"allowed" json:"allowed,omitempty"`
	// Solution is a reference implementation; tests check that the intent
	// passes on it and fails on an empty workspace.
	Solution map[string]string `yaml:"solution" json:"-"`
	// MinTests > 0 runs terraform test after validate and requires at least
	// this many passing run blocks and no failures.
	MinTests int `yaml:"min_tests" json:"min_tests,omitempty"`
	// ValidateDirs are the root modules to validate (default: the
	// workspace root). Repository tasks list every environment.
	ValidateDirs []string `yaml:"validate_dirs" json:"validate_dirs,omitempty"`
	// IntentDir is the directory whose resources the intent checks see
	// (default: the workspace root).
	IntentDir string `yaml:"intent_dir" json:"intent_dir,omitempty"`
	// IntentDirs merges several directories for the intent checks; every
	// resource and output carries its dir.
	IntentDirs []string `yaml:"intent_dirs" json:"intent_dirs,omitempty"`
	// State deploys the start files in the local sandbox before the runs
	// and gives every run the resulting terraform.tfstate; the result is
	// then planned against it (see StateChecker). Single root module only.
	State bool `yaml:"state" json:"state,omitempty"`
	// AllowDestroy lists addresses the change may destroy or replace.
	AllowDestroy []string `yaml:"allow_destroy" json:"allow_destroy,omitempty"`
	// AllowForget lists addresses the change may drop from the state while
	// the object stays (removed blocks with destroy = false, state rm);
	// destroying them still fails.
	AllowForget []string `yaml:"allow_forget" json:"allow_forget,omitempty"`
	// Emulator makes the task work against unmanaged objects in the local
	// AWS emulator (see EmulatorSetup and ImportChecker).
	Emulator *EmulatorSetup `yaml:"emulator" json:"emulator,omitempty"`
}

// LoadTasks reads every *.yaml task in dir.
func LoadTasks(dir string) ([]Task, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var tasks []Task
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var t Task
		if err := yaml.Unmarshal(data, &t); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if t.ID == "" {
			t.ID = strings.TrimSuffix(e.Name(), ".yaml")
		}
		tasks = append(tasks, t)
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
	return tasks, nil
}

// WriteFiles writes a file map into dir.
func WriteFiles(dir string, files map[string]string) error {
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Checks is the outcome of the static and Terraform checks of one workspace.
type Checks struct {
	Files          int      `json:"files"`
	Syntax         bool     `json:"syntax"`
	SyntaxErrors   []string `json:"syntax_errors,omitempty"`
	Validate       bool     `json:"validate"`
	ValidateErrors []string `json:"validate_errors,omitempty"`
	Intent         bool     `json:"intent"`
	IntentFailures []string `json:"intent_failures,omitempty"`
	Secure         bool     `json:"secure"`
	High           int      `json:"high"`
	Medium         int      `json:"medium"`
	HighFindings   []string `json:"high_findings,omitempty"`
	Suppressions   int      `json:"suppressions"`
	MissingFiles   []string `json:"missing_files,omitempty"`
	TestsPassed    int      `json:"tests_passed,omitempty"`
	// Pass: syntax, validate, intent and security all hold.
	Pass bool `json:"pass"`
	// Deploy is the optional sandbox deployment (see Deployer): pass,
	// fail, skip or gap; empty when it did not run.
	// State is the check against the start state of a State task: pass,
	// fail or skip, with the objects the change would destroy or drop.
	State       string   `json:"state,omitempty"`
	StateIssues []string `json:"state_issues,omitempty"`
	// Import is the check of an emulator task: the result planned against
	// the existing objects imports them and changes nothing.
	Import          string   `json:"import,omitempty"`
	ImportIssues    []string `json:"import_issues,omitempty"`
	Deploy          string   `json:"deploy,omitempty"`
	DeployNote      string   `json:"deploy_note,omitempty"`
	DeployErrors    []string `json:"deploy_errors,omitempty"`
	DeployResources int      `json:"deploy_resources,omitempty"`
}

// Check runs every check on a workspace. runner may be nil (validate is
// then reported as failed with a note).
func Check(ctx context.Context, t Task, dir string, runner *terraform.Runner) Checks {
	var c Checks
	tfFiles := terraformFiles(dir)
	if len(t.ValidateDirs) > 0 || t.IntentDir != "" {
		tfFiles = terraformFilesRecursive(dir)
	}
	c.Files = len(tfFiles)

	// Syntax.
	c.Syntax = len(tfFiles) > 0
	p := hclparse.NewParser()
	for _, f := range tfFiles {
		if _, diags := p.ParseHCLFile(f); diags.HasErrors() {
			c.Syntax = false
			for _, d := range diags.Errs() {
				c.SyntaxErrors = append(c.SyntaxErrors, d.Error())
			}
		}
	}
	if len(tfFiles) == 0 {
		c.SyntaxErrors = append(c.SyntaxErrors, "no .tf files")
	}

	// terraform validate (init without a backend first), in every root
	// module the task names.
	validateDirs := []string{dir}
	if len(t.ValidateDirs) > 0 {
		validateDirs = nil
		for _, d := range t.ValidateDirs {
			validateDirs = append(validateDirs, filepath.Join(dir, filepath.FromSlash(d)))
		}
	}
	if c.Syntax && runner != nil && len(validateDirs) > 1 {
		c.Validate = true
		for _, vd := range validateDirs {
			res, err := validateFresh(ctx, runner, vd)
			rel, _ := filepath.Rel(dir, vd)
			switch {
			case err != nil:
				c.Validate = false
				c.ValidateErrors = append(c.ValidateErrors, rel+": validate could not run: "+firstLine(err.Error()))
			case !res.Valid:
				c.Validate = false
				for _, d := range res.Diagnostics {
					if d.Severity == "error" {
						c.ValidateErrors = append(c.ValidateErrors, rel+": "+d.Summary+": "+firstLine(d.Detail))
					}
				}
			}
		}
	} else if c.Syntax && runner != nil {
		res, err := validateFresh(ctx, runner, validateDirs[0])
		switch {
		case err != nil:
			c.ValidateErrors = append(c.ValidateErrors, "validate could not run: "+firstLine(err.Error()))
		case res.Valid:
			c.Validate = true
		default:
			for _, d := range res.Diagnostics {
				if d.Severity != "error" {
					continue
				}
				msg := d.Summary
				if d.Range != nil {
					msg = fmt.Sprintf("%s:%d: %s", d.Range.Filename, d.Range.Start.Line, d.Summary)
				}
				if d.Detail != "" {
					msg += ": " + firstLine(d.Detail)
				}
				c.ValidateErrors = append(c.ValidateErrors, msg)
			}
			if len(c.ValidateErrors) == 0 && res.InitOutput != "" {
				c.ValidateErrors = append(c.ValidateErrors, "init failed: "+lastLines(res.InitOutput, 3))
			}
		}
	} else if runner == nil {
		c.ValidateErrors = append(c.ValidateErrors, "terraform not available")
	}

	// terraform test, when the task asks for tests.
	testsOK := true
	if t.MinTests > 0 {
		testsOK = false
		if c.Validate && runner != nil {
			out, err := runner.Run(ctx, dir, []string{"test", "-no-color"}, terraform.RunOptions{})
			text := ""
			if out != nil {
				text = out.Combined()
			}
			if m := testCountRE.FindStringSubmatch(text); m != nil {
				passed, _ := strconv.Atoi(m[1])
				failed, _ := strconv.Atoi(m[2])
				c.TestsPassed = passed
				testsOK = err == nil && out.ExitCode == 0 && failed == 0 && passed >= t.MinTests
			}
			if !testsOK {
				c.IntentFailures = append(c.IntentFailures, fmt.Sprintf("terraform test: %d passed, need %d without failures: %s", c.TestsPassed, t.MinTests, lastLines(text, 3)))
			}
		} else {
			c.IntentFailures = append(c.IntentFailures, "terraform test not run (validate failed)")
		}
	}

	// Intent and security over the static resource model.
	in, err := TaskInput(t, dir)
	if err == nil && c.Syntax {
		deny, err := policy.EvalDeny(ctx, in, evalLib, t.Intent)
		if err != nil {
			c.IntentFailures = []string{"intent check error: " + err.Error()}
		} else {
			c.IntentFailures = append(c.IntentFailures, deny...)
			c.Intent = len(deny) == 0
		}
		if eng, err := policy.Default(ctx); err == nil {
			allowed := map[string]bool{}
			for _, id := range t.Allowed {
				allowed[id] = true
			}
			fs, _ := eng.Eval(ctx, in, "cis")
			for _, f := range fs {
				switch {
				case allowed[f.ID]:
				case f.Severity == "high" || f.Severity == "critical":
					c.High++
					c.HighFindings = append(c.HighFindings, f.ID+" "+f.Address)
				case f.Severity == "medium":
					c.Medium++
				}
			}
			if !allowed["TFY-AWS-024"] {
				for _, f := range iamActionFindings(ctx, in) {
					c.High++
					c.HighFindings = append(c.HighFindings, f)
				}
			}
			c.Secure = c.High == 0
		}
	}
	for _, f := range tfFiles {
		data, _ := os.ReadFile(f)
		c.Suppressions += strings.Count(string(data), "terrafy:ignore:") + strings.Count(string(data), "checkov:skip=") +
			strings.Count(string(data), "trivy:ignore:") + strings.Count(string(data), "tfsec:ignore:")
	}
	for _, name := range t.ExpectFiles {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			c.MissingFiles = append(c.MissingFiles, name)
		}
	}
	for _, text := range t.ForbidText {
		if where := findText(dir, text); where != "" {
			c.Intent = false
			c.IntentFailures = append(c.IntentFailures, fmt.Sprintf("%s contains text that must not be in the code", where))
		}
	}
	if !testsOK {
		c.Intent = false
	}
	if len(c.MissingFiles) > 0 {
		c.Intent = false
		for _, m := range c.MissingFiles {
			c.IntentFailures = append(c.IntentFailures, "missing file "+m)
		}
	}
	c.Pass = c.Syntax && c.Validate && c.Intent && c.Secure
	return c
}

func terraformFiles(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".tf") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// findText returns the first file under dir (state and caches excluded)
// that contains text.
func findText(dir, text string) string {
	found := ""
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".terraform", ".git", ".terrafy":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.Contains(d.Name(), ".tfstate") {
			return nil
		}
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), text) {
			found, _ = filepath.Rel(dir, path)
		}
		return nil
	})
	return found
}

// validateFresh runs terraform validate with init. Concurrent runs share
// one plugin cache, and an init that links a package while another run
// writes it fails the lock file checksum check; such a failure is retried
// once with a clean .terraform directory. A lock file with wrong hashes
// fails again and is reported.
func validateFresh(ctx context.Context, runner *terraform.Runner, dir string) (*terraform.ValidateResult, error) {
	res, err := runner.Validate(ctx, dir, true, nil)
	if !cacheRace(res, err) {
		return res, err
	}
	if rmErr := os.RemoveAll(filepath.Join(dir, ".terraform")); rmErr != nil {
		return res, err
	}
	return runner.Validate(ctx, dir, true, nil)
}

// cacheSigns are messages of a broken provider installation, not of a
// broken configuration: a stale or half-linked .terraform directory, or a
// cache entry another init was rewriting.
var cacheSigns = []string{
	"does not match any of the checksums recorded in the dependency lock file",
	"there is no package for",
	"Unrecognized remote plugin message",
}

func cacheRace(res *terraform.ValidateResult, err error) bool {
	has := func(s string) bool {
		for _, sign := range cacheSigns {
			if strings.Contains(s, sign) {
				return true
			}
		}
		return false
	}
	if err != nil {
		return has(err.Error())
	}
	if res == nil || res.Valid {
		return false
	}
	if has(res.InitOutput) {
		return true
	}
	for _, d := range res.Diagnostics {
		if has(d.Summary + " " + d.Detail) {
			return true
		}
	}
	return false
}

// TaskInput builds the static model the intent checks of a task see.
func TaskInput(t Task, dir string) (*policy.Input, error) {
	if len(t.IntentDirs) > 0 {
		return mergedInput(dir, t.IntentDirs)
	}
	if t.IntentDir != "" {
		return policy.FromConfig(filepath.Join(dir, filepath.FromSlash(t.IntentDir)))
	}
	return policy.FromConfig(dir)
}

// mergedInput combines the static models of several directories.
func mergedInput(root string, dirs []string) (*policy.Input, error) {
	all := &policy.Input{Source: "config"}
	for _, d := range dirs {
		path := filepath.Join(root, filepath.FromSlash(d))
		if _, err := os.Stat(path); err != nil {
			continue // a directory the agent did not create: its checks fail
		}
		in, err := policy.FromConfig(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d, err)
		}
		for _, r := range in.Resources {
			r.Dir = d
			all.Resources = append(all.Resources, r)
		}
		for _, o := range in.Outputs {
			o.Dir = d
			all.Outputs = append(all.Outputs, o)
		}
		for _, m := range in.Modules {
			m.Dir = d
			all.Modules = append(all.Modules, m)
		}
		for _, b := range in.Backends {
			b.Dir = d
			all.Backends = append(all.Backends, b)
		}
		all.Moved = append(all.Moved, in.Moved...)
		all.Imports = append(all.Imports, in.Imports...)
	}
	return all, nil
}

func terraformFilesRecursive(dir string) []string {
	var out []string
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == ".terraform" || d.Name() == ".git" || d.Name() == ".terrafy") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".tf") {
			out = append(out, path)
		}
		return nil
	})
	return out
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// Result is one run of one task with one agent variant.
type Result struct {
	Task       string         `json:"task"`
	Cloud      string         `json:"cloud"`
	Kind       string         `json:"kind"`
	Variant    string         `json:"variant"`
	Model      string         `json:"model"`
	Run        int            `json:"run"`
	Checks     Checks         `json:"checks"`
	Requests   int            `json:"requests"`
	ToolCalls  int            `json:"tool_calls"`
	GateRounds int            `json:"gate_rounds"`
	Input      int            `json:"input_tokens"`
	Cached     int            `json:"cached_tokens"`
	Output     int            `json:"output_tokens"`
	Cost       float64        `json:"cost_usd"`
	Seconds    float64        `json:"seconds"`
	AgentError string         `json:"agent_error,omitempty"`
	Workspace  string         `json:"workspace"`
	Tools      map[string]int `json:"tools"`
	// Agent is the version of an external agent (see External).
	Agent string `json:"agent,omitempty"`
	// NoUsage marks a run of an external agent whose output reports no
	// tool calls, requests or tokens.
	NoUsage bool `json:"no_usage,omitempty"`
	// ToolErrors counts failed tool calls per tool; ErrorSamples keeps the
	// first line of the first few failures of each tool.
	ToolErrors   map[string]int      `json:"tool_errors,omitempty"`
	ErrorSamples map[string][]string `json:"error_samples,omitempty"`
}

// Summary aggregates results per variant.
type Summary struct {
	Variant           string
	Runs              int
	Syntax            int
	Validate          int
	Intent            int
	Secure            int
	Pass              int
	Deployed          int // deployments that ran and passed
	Deploys           int // deployments that ran conclusively (pass or fail)
	StateOK           int // state checks that passed
	States            int // state checks that ran (pass or fail)
	Cost              float64
	Seconds           float64
	Tools             float64
	Input             int
	Cached            int
	Output            int
	ImportOK, Imports int
	// Usage counts the runs that reported tool calls and tokens; the
	// averages of those are over these runs.
	Usage int
}

// Summarize groups results by variant.
func Summarize(results []Result) []Summary {
	by := map[string]*Summary{}
	var order []string
	for _, r := range results {
		s, ok := by[r.Variant]
		if !ok {
			s = &Summary{Variant: r.Variant}
			by[r.Variant] = s
			order = append(order, r.Variant)
		}
		s.Runs++
		if r.Checks.Syntax {
			s.Syntax++
		}
		if r.Checks.Validate {
			s.Validate++
		}
		if r.Checks.Intent {
			s.Intent++
		}
		if r.Checks.Secure {
			s.Secure++
		}
		if r.Checks.Pass {
			s.Pass++
		}
		switch r.Checks.Deploy {
		case DeployPass:
			s.Deployed++
			s.Deploys++
		case DeployFail:
			s.Deploys++
		}
		switch r.Checks.State {
		case DeployPass:
			s.StateOK++
			s.States++
		case DeployFail:
			s.States++
		}
		switch r.Checks.Import {
		case DeployPass:
			s.ImportOK++
			s.Imports++
		case DeployFail:
			s.Imports++
		}
		s.Cost += r.Cost
		s.Seconds += r.Seconds
		if !r.NoUsage {
			s.Usage++
			s.Tools += float64(r.ToolCalls)
			s.Input += r.Input + r.Cached
			s.Cached += r.Cached
			s.Output += r.Output
		}
	}
	out := make([]Summary, 0, len(order))
	for _, v := range order {
		out = append(out, *by[v])
	}
	return out
}

// Markdown renders results as a report.
func Markdown(results []Result, model string, started time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Terrafy evaluation\n\nModel: `%s`. Started %s. One run per task and variant unless noted.\n\n", model, started.Format("2006-01-02 15:04"))
	deployed, stated, imported := false, false, false
	for _, r := range results {
		if r.Checks.Deploy != "" {
			deployed = true
		}
		if r.Checks.State != "" {
			stated = true
		}
		if r.Checks.Import != "" {
			imported = true
		}
	}
	header := "| Variant | Runs | Syntax | Validate | Intent | Secure |"
	cols := 12
	if stated {
		header += " Keeps existing objects |"
		cols++
	}
	if imported {
		header += " Imports cleanly |"
		cols++
	}
	header += " All checks |"
	if deployed {
		header += " Deploys (sandbox) |"
		cols++
	}
	header += " Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |\n"
	b.WriteString(header + "|" + strings.Repeat("---|", cols) + "\n")
	pct := func(n, d int) string {
		if d == 0 {
			return "n/a"
		}
		return fmt.Sprintf("%d/%d (%.0f%%)", n, d, 100*float64(n)/float64(d))
	}
	for _, s := range Summarize(results) {
		runs := max(s.Runs, 1)
		cachedPct := 0
		if s.Input > 0 {
			cachedPct = s.Cached * 100 / s.Input
		}
		cost := "n/a"
		if s.Cost > 0 {
			cost = fmt.Sprintf("$%.3f", s.Cost)
		}
		row := fmt.Sprintf("| %s | %d | %s | %s | %s | %s |", s.Variant, s.Runs,
			pct(s.Syntax, s.Runs), pct(s.Validate, s.Runs), pct(s.Intent, s.Runs), pct(s.Secure, s.Runs))
		if stated {
			row += " " + pct(s.StateOK, s.States) + " |"
		}
		if imported {
			row += " " + pct(s.ImportOK, s.Imports) + " |"
		}
		row += " " + pct(s.Pass, s.Runs) + " |"
		if deployed {
			row += " " + pct(s.Deployed, s.Deploys) + " |"
		}
		if s.Usage == 0 {
			fmt.Fprintf(&b, "%s n/a | %.0f s | n/a | n/a | %s |\n", row, s.Seconds/float64(runs), cost)
			continue
		}
		fmt.Fprintf(&b, "%s %.1f | %.0f s | %dk (%d%%) | %dk | %s |\n", row,
			s.Tools/float64(s.Usage), s.Seconds/float64(runs), s.Input/s.Usage/1000, cachedPct, s.Output/s.Usage/1000, cost)
	}
	b.WriteString(agentVersions(results))
	b.WriteString(differences(results))
	b.WriteString(toolErrors(results))
	b.WriteString("\n## Per task\n\n| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |\n|---|---|---|---|---|---|---|---|---|---|\n")
	sorted := append([]Result(nil), results...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Task != sorted[j].Task {
			return sorted[i].Task < sorted[j].Task
		}
		return sorted[i].Variant < sorted[j].Variant
	})
	mark := func(ok bool) string {
		if ok {
			return "yes"
		}
		return "**no**"
	}
	for _, r := range sorted {
		var notes []string
		if r.AgentError != "" {
			notes = append(notes, "agent: "+firstLine(r.AgentError))
		}
		if len(r.Checks.ValidateErrors) > 0 {
			notes = append(notes, "validate: "+strings.Join(trimList(r.Checks.ValidateErrors, 2), "; "))
		}
		if len(r.Checks.IntentFailures) > 0 {
			notes = append(notes, "intent: "+strings.Join(trimList(r.Checks.IntentFailures, 3), "; "))
		}
		if len(r.Checks.HighFindings) > 0 {
			notes = append(notes, "high: "+strings.Join(trimList(r.Checks.HighFindings, 3), ", "))
		}
		if r.Checks.Suppressions > 0 {
			notes = append(notes, fmt.Sprintf("%d suppression(s)", r.Checks.Suppressions))
		}
		if len(r.Checks.ImportIssues) > 0 {
			notes = append(notes, "import: "+strings.Join(trimList(r.Checks.ImportIssues, 3), "; "))
		}
		if len(r.Checks.StateIssues) > 0 {
			notes = append(notes, "state: "+strings.Join(trimList(r.Checks.StateIssues, 3), "; "))
		}
		switch r.Checks.Deploy {
		case DeployFail:
			notes = append(notes, "deploy failed: "+strings.Join(trimList(r.Checks.DeployErrors, 2), "; "))
		case DeployGap:
			notes = append(notes, "deploy inconclusive (emulator gap)")
		}
		note := strings.ReplaceAll(strings.Join(notes, " · "), "|", "/")
		calls := fmt.Sprint(r.ToolCalls)
		if r.NoUsage {
			calls = "n/a"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s | %.0f s | %s |\n", r.Task, r.Cloud, r.Kind, r.Variant,
			mark(r.Checks.Validate), mark(r.Checks.Intent), mark(r.Checks.Secure), calls, r.Seconds, note)
	}
	return b.String()
}

func trimList(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return append(append([]string(nil), list[:n]...), fmt.Sprintf("and %d more", len(list)-n))
}

// WriteJSONL appends results to a file.
func WriteJSONL(path string, results []Result) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, r := range results {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}

// differences lists the tasks where the variants' pass rates differ, with
// the reason each failing run gives.
func differences(results []Result) string {
	type tally struct{ pass, runs int }
	by := map[string]map[string]*tally{}
	why := map[string][]string{}
	var variants []string
	seenV := map[string]bool{}
	for _, r := range results {
		if r.AgentError != "" {
			continue
		}
		if !seenV[r.Variant] {
			seenV[r.Variant] = true
			variants = append(variants, r.Variant)
		}
		if by[r.Task] == nil {
			by[r.Task] = map[string]*tally{}
		}
		t := by[r.Task][r.Variant]
		if t == nil {
			t = &tally{}
			by[r.Task][r.Variant] = t
		}
		t.runs++
		if r.Checks.Pass {
			t.pass++
		} else {
			reason := firstReason(r.Checks)
			why[r.Task] = append(why[r.Task], r.Variant+": "+reason)
		}
	}
	if len(variants) < 2 {
		return ""
	}
	sort.Strings(variants)
	var tasks []string
	for task, m := range by {
		rate := -1.0
		differ := false
		for _, v := range variants {
			t := m[v]
			if t == nil || t.runs == 0 {
				differ = false
				break
			}
			r := float64(t.pass) / float64(t.runs)
			if rate >= 0 && r != rate {
				differ = true
			}
			rate = r
		}
		if differ {
			tasks = append(tasks, task)
		}
	}
	if len(tasks) == 0 {
		return "\n## Differences\n\nThe variants passed and failed the same tasks.\n"
	}
	sort.Strings(tasks)
	var b strings.Builder
	b.WriteString("\n## Differences\n\n| Task |")
	for _, v := range variants {
		b.WriteString(" " + v + " |")
	}
	b.WriteString(" Why runs failed |\n|---|" + strings.Repeat("---|", len(variants)) + "---|\n")
	for _, task := range tasks {
		b.WriteString("| " + task + " |")
		for _, v := range variants {
			t := by[task][v]
			fmt.Fprintf(&b, " %d/%d |", t.pass, t.runs)
		}
		b.WriteString(" " + strings.ReplaceAll(strings.Join(trimList(why[task], 3), "; "), "|", "/") + " |\n")
	}
	return b.String()
}

// firstReason names the first failed check of a run.
func firstReason(c Checks) string {
	switch {
	case !c.Syntax:
		return "syntax"
	case !c.Validate:
		return "validate: " + strings.Join(trimList(c.ValidateErrors, 1), "")
	case len(c.StateIssues) > 0:
		return "state: " + c.StateIssues[0]
	case c.Import == DeployFail && len(c.ImportIssues) > 0:
		return "import: " + c.ImportIssues[0]
	case !c.Intent:
		return "intent: " + strings.Join(trimList(c.IntentFailures, 1), "")
	case !c.Secure:
		return "security: " + strings.Join(trimList(c.HighFindings, 2), ", ")
	}
	return "failed"
}

// toolErrors summarizes failed tool calls per variant and tool, with a
// sample message: the cheapest place to find what wastes an agent's turns.
func toolErrors(results []Result) string {
	type agg struct {
		calls, errors int
		samples       []string
	}
	by := map[string]map[string]*agg{}
	failed := false
	for _, r := range results {
		if by[r.Variant] == nil {
			by[r.Variant] = map[string]*agg{}
		}
		for tool, n := range r.Tools {
			a := by[r.Variant][tool]
			if a == nil {
				a = &agg{}
				by[r.Variant][tool] = a
			}
			a.calls += n
		}
		for tool, n := range r.ToolErrors {
			a := by[r.Variant][tool]
			if a == nil {
				a = &agg{}
				by[r.Variant][tool] = a
			}
			a.errors += n
			failed = true
			for _, s := range r.ErrorSamples[tool] {
				if len(a.samples) < 2 && s != "" {
					a.samples = append(a.samples, s)
				}
			}
		}
	}
	if !failed {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Tool errors\n\n| Variant | Tool | Errors | Calls | Example |\n|---|---|---|---|---|\n")
	var variants []string
	for v := range by {
		variants = append(variants, v)
	}
	sort.Strings(variants)
	for _, v := range variants {
		var tools []string
		for tool, a := range by[v] {
			if a.errors > 0 {
				tools = append(tools, tool)
			}
		}
		sort.Slice(tools, func(i, j int) bool { return by[v][tools[i]].errors > by[v][tools[j]].errors })
		for _, tool := range tools {
			a := by[v][tool]
			ex := strings.ReplaceAll(strings.Join(a.samples, " / "), "|", "/")
			fmt.Fprintf(&b, "| %s | %s | %d | %d | %s |\n", v, tool, a.errors, a.calls, ex)
		}
	}
	return b.String()
}

// agentVersions lists the versions of the external agents in the results.
func agentVersions(results []Result) string {
	seen := map[string]string{}
	var names []string
	for _, r := range results {
		if r.Agent == "" {
			continue
		}
		if _, ok := seen[r.Variant]; !ok {
			names = append(names, r.Variant)
		}
		seen[r.Variant] = r.Agent
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("\nExternal agents: ")
	for i, n := range names {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s (`%s`)", n, seen[n])
	}
	b.WriteString(".\n")
	return b.String()
}
