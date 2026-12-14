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
	out, err := r.Run(ctx, dir, []string{"validate", "-json", "-no-color"}, RunOptions{})
	if err != nil {
		return nil, err
	}
	var v tfjson.ValidateOutput
	if err := json.Unmarshal([]byte(out.Stdout), &v); err != nil {
		return nil, fmt.Errorf("validate produced no JSON: %s", tail(out.Combined(), 2000))
	}
	res.Valid, res.Errors, res.Warnings, res.Diagnostics = v.Valid, v.ErrorCount, v.WarningCount, v.Diagnostics
	return res, nil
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
