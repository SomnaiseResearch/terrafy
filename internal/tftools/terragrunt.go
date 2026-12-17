package tftools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	tfjson "github.com/hashicorp/terraform-json"

	"github.com/SomnaiseResearch/terrafy/internal/proc"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// terragruntUnit reports whether dir is a Terragrunt unit: a directory
// with a terragrunt.hcl and no .tf files of its own.
func terragruntUnit(env *tools.Env, dir string) (string, bool) {
	abs, ok := env.Resolve(dir)
	if !ok {
		return "", false
	}
	if st, err := os.Stat(abs); err == nil && !st.IsDir() {
		abs = filepath.Dir(abs)
	}
	if _, err := os.Stat(filepath.Join(abs, "terragrunt.hcl")); err != nil {
		return "", false
	}
	tf, _ := filepath.Glob(filepath.Join(abs, "*.tf"))
	return abs, len(tf) == 0
}

// terragruntExecRE finds Terragrunt constructs that run programs: run_cmd
// and hooks run on this machine during plan.
var terragruntExecRE = regexp.MustCompile(`\brun_cmd\s*\(|\b(before|after|error)_hook\s*"`)

// terragruntRuns lists the programs Terragrunt runs for a unit: run_cmd
// and hooks in its terragrunt.hcl and in the files it may include (*.hcl
// in the parent directories, such as root.hcl, and in their _common style
// directories), and external data sources and provisioners of a local
// terraform source module.
func terragruntRuns(unit string) []string {
	var out []string
	scan := func(path string) {
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		name := filepath.Base(path)
		if rel, err := filepath.Rel(unit, path); err == nil {
			name = filepath.ToSlash(rel)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if terragruntExecRE.MatchString(line) {
				out = append(out, fmt.Sprintf("%s:%d: %s", name, i+1, strings.TrimSpace(line)))
			}
		}
	}
	scan(filepath.Join(unit, "terragrunt.hcl"))
	dir := unit
	for depth := 0; depth < 8; depth++ {
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
		files, _ := filepath.Glob(filepath.Join(dir, "*.hcl"))
		shared, _ := filepath.Glob(filepath.Join(dir, "_*", "*.hcl"))
		for _, f := range append(files, shared...) {
			if filepath.Base(f) != ".terraform.lock.hcl" {
				scan(f)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			break // the repository root
		}
	}
	if src := localSource(unit); src != "" {
		for _, c := range terraform.ExecConstructs(src) {
			out = append(out, fmt.Sprintf("source module %s:%d: %s %s", c.File, c.Line, c.Kind, c.Address))
		}
	}
	return out
}

var tgSourceRE = regexp.MustCompile(`(?m)^\s*source\s*=\s*"([^"]+)"`)

// localSource returns the directory of a unit's terraform source when it
// is local (../../modules//vpc), else "".
func localSource(unit string) string {
	data, err := os.ReadFile(filepath.Join(unit, "terragrunt.hcl"))
	if err != nil {
		return ""
	}
	m := tgSourceRE.FindStringSubmatch(string(data))
	if m == nil || !(strings.HasPrefix(m[1], ".") || strings.HasPrefix(m[1], "/")) {
		return ""
	}
	src := strings.Replace(m[1], "//", "/", 1)
	if !filepath.IsAbs(src) {
		src = filepath.Join(unit, src)
	}
	return src
}

// runTerragrunt runs terragrunt non-interactively in a unit.
func runTerragrunt(ctx context.Context, unit string, timeout time.Duration, args ...string) (string, string, int, error) {
	bin, err := exec.LookPath("terragrunt")
	if err != nil {
		return "", "", -1, fmt.Errorf("this is a Terragrunt unit (terragrunt.hcl, no .tf files), and terragrunt is not installed")
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Dir = unit
	// Terragrunt runs terraform: stop both, gently first, so a state lock
	// is released and nothing keeps running after a cancel.
	proc.Terraform(cmd)
	cmd.Env = append(os.Environ(), "TF_IN_AUTOMATION=1", "TF_INPUT=0", "TG_NON_INTERACTIVE=true", "TERRAGRUNT_NON_INTERACTIVE=true", "NO_COLOR=1")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			return out.String(), errb.String(), -1, err
		}
	}
	return out.String(), errb.String(), code, nil
}

// terragruntPlan plans a unit, saves the plan next to Terrafy's other
// plans and analyzes it like a Terraform plan.
func (e *Engine) terragruntPlan(ctx context.Context, unit string) (*terraform.Analysis, string, error) {
	outDir := filepath.Join(e.Home, "plans", sanitize(unit))
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, "", err
	}
	planFile := filepath.Join(outDir, "terragrunt.tfplan")
	stdout, stderr, code, err := runTerragrunt(ctx, unit, 30*time.Minute, "plan", "-input=false", "-no-color", "-detailed-exitcode", "-out="+planFile)
	if err != nil {
		return nil, "", err
	}
	if code != 0 && code != 2 {
		return nil, "", fmt.Errorf("terragrunt plan failed:\n%s", tail(strings.TrimSpace(stderr+"\n"+stdout), 6000))
	}
	show, stderr, code, err := runTerragrunt(ctx, unit, 5*time.Minute, "show", "-json", "-no-color", planFile)
	if err != nil {
		return nil, "", err
	}
	if code != 0 {
		return nil, "", fmt.Errorf("terragrunt show failed: %s", tail(stderr, 2000))
	}
	// Terragrunt may print its own log lines before the JSON.
	if i := strings.Index(show, "{"); i > 0 {
		show = show[i:]
	}
	var p tfjson.Plan
	if err := json.Unmarshal([]byte(show), &p); err != nil {
		return nil, "", fmt.Errorf("terragrunt show -json: %w", err)
	}
	planJSON := filepath.Join(outDir, "terragrunt.tfplan.json")
	_ = os.WriteFile(planJSON, []byte(show), 0o600)
	return terraform.Analyze(&p), planJSON, nil
}

// terragruntSyntax parses changed terragrunt.hcl files and returns their
// syntax errors as gate findings.
func terragruntSyntax(files []string) []gateFinding {
	var out []gateFinding
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		_, diags := hclsyntax.ParseConfig(src, filepath.Base(f), hcl.Pos{Line: 1, Column: 1})
		for _, d := range diags {
			if d.Severity != hcl.DiagError {
				continue
			}
			line := 0
			if d.Subject != nil {
				line = d.Subject.Start.Line
			}
			out = append(out, gateFinding{blocking: true, text: fmt.Sprintf("schema: %s:%d: %s: %s", f, line, d.Summary, d.Detail)})
		}
	}
	return out
}

// terragruntRisk raises an action to dangerous when the unit runs programs
// (run_cmd, hooks): Terragrunt runs them on this machine.
func terragruntRisk(a *tools.Action, unit string) {
	runs := terragruntRuns(unit)
	if len(runs) == 0 {
		return
	}
	a.Risk = tools.RiskDangerous
	a.Reasons = append(a.Reasons, "the unit's Terragrunt configuration runs programs on this machine (run_cmd, hooks, external data):")
	if len(runs) > 6 {
		runs = append(runs[:6], "and more")
	}
	for _, r := range runs {
		a.Reasons = append(a.Reasons, "  "+r)
	}
}
