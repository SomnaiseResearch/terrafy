package terraform

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"
)

// ValidateResult is a parsed `terraform validate -json`.
type ValidateResult struct {
	Valid       bool
	Errors      int
	Warnings    int
	Diagnostics []tfjson.Diagnostic
	// InitOutput is set when init had to run first.
	InitOutput string
}

// Validate runs validate, initializing without a backend first when needed.
func (r *Runner) Validate(ctx context.Context, dir string, allowInit bool, onOutput func(string)) (*ValidateResult, error) {
	res := &ValidateResult{}
	if _, err := os.Stat(filepath.Join(dir, ".terraform")); err != nil {
		if !allowInit {
			return nil, fmt.Errorf("%s is not initialized; run tf_init first", dir)
		}
		out, err := r.Init(ctx, dir, false, false, onOutput)
		if err != nil {
			return nil, err
		}
		res.InitOutput = out.Combined()
		if out.ExitCode != 0 {
			return res, fmt.Errorf("init failed:\n%s", tail(out.Combined(), 4000))
		}
	}
	v, err := r.validateOnly(ctx, dir)
	if err != nil {
		return nil, err
	}
	// A module call added (or its source changed) since the last init:
	// install it, as the user would, and validate again.
	if allowInit && needsModuleInstall(v) {
		out, err := r.Init(ctx, dir, false, false, onOutput)
		if err == nil && out.ExitCode == 0 {
			res.InitOutput += out.Combined()
			if again, err := r.validateOnly(ctx, dir); err == nil {
				v = again
			}
		}
	}
	v.InitOutput = res.InitOutput
	return v, nil
}

// needsModuleInstall reports whether validate failed (also) because a module
// is not installed or its source changed since the last init.
func needsModuleInstall(v *ValidateResult) bool {
	if v == nil || v.Valid {
		return false
	}
	for _, d := range v.Diagnostics {
		if d.Severity == tfjson.DiagnosticSeverityError && (d.Summary == "Module not installed" || d.Summary == "Module source has changed") {
			return true
		}
	}
	return false
}

// validateOnly runs terraform validate in an initialized directory. A
// module without providers and modules has no .terraform directory even
// after init, so this does not look for one.
func (r *Runner) validateOnly(ctx context.Context, dir string) (*ValidateResult, error) {
	out, err := r.Run(ctx, dir, []string{"validate", "-json", "-no-color"}, RunOptions{})
	if err != nil {
		return nil, err
	}
	var v tfjson.ValidateOutput
	if err := json.Unmarshal([]byte(out.Stdout), &v); err != nil {
		return nil, fmt.Errorf("validate produced no JSON: %s", tail(out.Combined(), 2000))
	}
	return &ValidateResult{Valid: v.Valid, Errors: v.ErrorCount, Warnings: v.WarningCount, Diagnostics: v.Diagnostics}, nil
}

// ValidateCopy validates a module without touching it. An initialized
// module is validated in place; otherwise the project is copied, the copy
// is initialized from the plugin cache (see InitScratch) and validated.
// That leaves no .terraform directory or lock file behind in the user's
// workspace, needs no provider download, and never rewrites the shared
// plugin cache, which an init of a directory without lock file does.
func (r *Runner) ValidateCopy(ctx context.Context, projectRoot, moduleDir string) (*ValidateResult, error) {
	if _, err := os.Stat(filepath.Join(moduleDir, ".terraform")); err == nil {
		return r.Validate(ctx, moduleDir, false, nil)
	}
	work, err := os.MkdirTemp("", "terrafy-validate-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	if err := copyConfig(projectRoot, work); err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(projectRoot, moduleDir)
	if err != nil || strings.HasPrefix(rel, "..") {
		// The module lies outside the project: copy it alone.
		rel = "."
		if err := copyConfig(moduleDir, work); err != nil {
			return nil, err
		}
	}
	dir := filepath.Join(work, rel)
	out, err := r.InitScratch(ctx, dir, nil)
	if err != nil {
		return nil, err
	}
	res := &ValidateResult{InitOutput: out.Combined()}
	if out.ExitCode != 0 {
		return res, fmt.Errorf("init failed:\n%s", tail(out.Combined(), 4000))
	}
	v, err := r.validateOnly(ctx, dir)
	if err != nil {
		return res, err
	}
	v.InitOutput = res.InitOutput
	return v, nil
}

// FormatDiagnostics renders diagnostics with file, line and source snippet.
func FormatDiagnostics(dir string, diags []tfjson.Diagnostic) string {
	var b strings.Builder
	for _, d := range diags {
		loc := ""
		if d.Range != nil {
			loc = fmt.Sprintf("%s:%d: ", d.Range.Filename, d.Range.Start.Line)
		}
		fmt.Fprintf(&b, "%s%s: %s\n", loc, d.Severity, d.Summary)
		if d.Detail != "" {
			b.WriteString("  " + strings.ReplaceAll(strings.TrimSpace(d.Detail), "\n", "\n  ") + "\n")
		}
		if d.Snippet != nil && strings.TrimSpace(d.Snippet.Code) != "" {
			if d.Snippet.Context != nil && *d.Snippet.Context != "" {
				fmt.Fprintf(&b, "  in %s\n", *d.Snippet.Context)
			}
			for i, line := range strings.Split(strings.TrimRight(d.Snippet.Code, "\n"), "\n") {
				fmt.Fprintf(&b, "  %4d | %s\n", d.Snippet.StartLine+i, line)
			}
		}
	}
	return b.String()
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}
