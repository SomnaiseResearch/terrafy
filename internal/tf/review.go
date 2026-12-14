package tf

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/SomnaiseResearch/terra/internal/runner"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// Review runs external tools against staged Terraform, without passing raw
// scanner results (which can include code and input values) to the model.
func Review(ctx context.Context, p *project.Project, tool string) (string, error) {
	dir, err := os.MkdirTemp("", "terra-review-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	if err := snapshot(p, dir); err != nil {
		return "", err
	}
	switch tool {
	case "tflint":
		raw, err := runner.Run(ctx, dir, []string{"TFLINT_NO_UPGRADE_CHECK=1"}, 8<<20, "tflint", "--format=json", "--force", "--recursive")
		if err != nil {
			return "", fmt.Errorf("TFLint failed: %w", err)
		}
		return lintReport(raw)
	case "trivy":
		raw, err := runner.Run(ctx, dir, nil, 24<<20, "trivy", "config", "--quiet", "--skip-version-check", "--skip-check-update", "--format", "json", ".")
		if err != nil {
			return "", fmt.Errorf("Trivy config failed: %w", err)
		}
		return trivyReport(raw)
	case "test":
		if err := planOnly(dir); err != nil {
			return "", err
		}
		raw, err := runner.Run(ctx, dir, terraformEnv(p), 8<<20, "terraform", "test", "-json", "-no-color")
		if err != nil && len(raw) == 0 {
			return "", fmt.Errorf("terraform test: %w", err)
		}
		return testReport(raw, err)
	default:
		return "", errors.New("choose test, tflint or trivy")
	}
}

func lintReport(raw []byte) (string, error) {
	var report struct {
		Issues []struct {
			Rule    struct{ Name, Severity string }
			Message string
			Range   struct {
				Filename string
				Start    struct{ Line int }
			}
		}
		Errors []json.RawMessage
	}
	if json.Unmarshal(raw, &report) != nil || report.Issues == nil || len(report.Errors) > 0 {
		return "", errors.New("incomplete TFLint report")
	}
	var out strings.Builder
	fmt.Fprintf(&out, "TFLint · %d issues\n", len(report.Issues))
	for _, issue := range report.Issues {
		fmt.Fprintf(&out, "%s:%d %s %s · %s\n", issue.Range.Filename, issue.Range.Start.Line, issue.Rule.Severity, issue.Rule.Name, issue.Message)
	}
	return Redact(out.String()), nil
}
func trivyReport(raw []byte) (string, error) {
	var report struct {
		Results []struct {
			Target            string
			Misconfigurations []struct {
				ID, Severity, Title string
				CauseMetadata       struct{ StartLine int }
			}
		}
	}
	if json.Unmarshal(raw, &report) != nil || len(report.Results) == 0 {
		return "", errors.New("no usable Trivy results")
	}
	var out strings.Builder
	count := 0
	for _, result := range report.Results {
		for _, issue := range result.Misconfigurations {
			fmt.Fprintf(&out, "%s:%d %s %s · %s\n", result.Target, issue.CauseMetadata.StartLine, issue.Severity, issue.ID, issue.Title)
			count++
		}
	}
	return fmt.Sprintf("Trivy · %d findings\n%s", count, Redact(out.String())), nil
}

// terraform test defaults to apply. Check the actual copied test files.
func planOnly(dir string) error {
	count := 0
	for _, pattern := range []string{"*.tftest.hcl", "tests/*.tftest.hcl"} {
		paths, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			return err
		}
		for _, path := range paths {
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			body, d := Parse(path, src)
			if d.HasErrors() {
				return fmt.Errorf("invalid test: %s", filepath.Base(path))
			}
			for _, block := range body.Blocks {
				if block.Type != "run" {
					continue
				}
				a := block.Body.Attributes["command"]
				if a == nil {
					return errors.New("test refused: missing command defaults to apply")
				}
				tr, ok := a.Expr.(*hclsyntax.ScopeTraversalExpr)
				if !ok || len(tr.Traversal) != 1 || tr.Traversal.RootName() != "plan" {
					return errors.New("test refused: every run must explicitly use command = plan")
				}
				count++
			}
		}
	}
	if count == 0 {
		return errors.New("no plan-only test runs in root or tests/")
	}
	return nil
}
func testReport(raw []byte, exit error) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var out strings.Builder
	passed := 0
	for {
		var event struct {
			Type       string
			Run        struct{ Run, Status string } `json:"test_run"`
			Summary    struct{ Passed int }         `json:"test_summary"`
			Diagnostic struct{ Severity, Summary string }
		}
		if err := dec.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			return "", errors.New("invalid test event stream")
		}
		switch event.Type {
		case "test_run":
			if event.Run.Status != "" {
				fmt.Fprintf(&out, "%s · %s\n", event.Run.Status, event.Run.Run)
			}
		case "diagnostic":
			fmt.Fprintf(&out, "%s · %s\n", event.Diagnostic.Severity, event.Diagnostic.Summary)
		case "test_summary":
			passed = event.Summary.Passed
		}
	}
	if exit != nil || passed == 0 {
		return "", fmt.Errorf("terraform test failed or completed no tests\n%s", Redact(out.String()))
	}
	return fmt.Sprintf("Terraform test · %d passed\n%s", passed, Redact(out.String())), nil
}
