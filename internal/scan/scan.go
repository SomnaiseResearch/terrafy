// Package scan isolates local CLI scanners from one another and projects
// only review metadata from their reports. No tool gets a user-supplied argv.
package scan

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/SomnaiseResearch/terra/internal/runner"
	"github.com/SomnaiseResearch/terra/internal/tf"
)

//go:embed policy/main.rego
var policy []byte

var Names = []string{"tflint", "trivy", "checkov", "tfsec", "terrascan", "kics", "gitleaks", "conftest"}

var errNoRules = errors.New("no applicable rules reported")

type Issue struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	File     string `json:"file"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
}
type Result struct {
	Tool   string  `json:"tool"`
	Status string  `json:"status"`
	Detail string  `json:"detail,omitempty"`
	Issues []Issue `json:"issues"`
}

// Run limits concurrency to two scanner processes, keeping report order stable.
func Run(ctx context.Context, p *project.Project, selection string) ([]Result, error) {
	names := Names
	if selection != "all" {
		if !slices.Contains(Names, selection) {
			return nil, fmt.Errorf("choose all, test or %s", strings.Join(Names, ", "))
		}
		names = []string{selection}
	}
	results := make([]Result, len(names))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 2)
	for i, name := range names {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			r := Result{Tool: name, Issues: []Issue{}}
			defer func() { results[i] = r }()
			if _, err := exec.LookPath(name); err != nil {
				r.Status = "missing"
				r.Detail = "not on PATH"
				return
			}
			items, err := one(ctx, p, name)
			if errors.Is(err, errNoRules) {
				r.Status = "skipped"
				r.Detail = err.Error()
				return
			}
			if err != nil {
				r.Status = "error"
				r.Detail = tf.Redact(err.Error())
				return
			}
			r.Status = "pass"
			if len(items) > 0 {
				r.Status = "findings"
				r.Issues = items
			}
		})
	}
	wg.Wait()
	return results, ctx.Err()
}

func Format(results []Result) string {
	var out, body strings.Builder
	for _, r := range results {
		fmt.Fprintf(&out, "%-11s %-9s %3d  %s\n", r.Tool, r.Status, len(r.Issues), r.Detail)
		for _, i := range r.Issues {
			file := i.File
			if i.Line > 0 {
				file += fmt.Sprintf(":%d", i.Line)
			}
			fmt.Fprintf(&body, "%-9s %s  %s  %s · %s\n", i.Severity, file, r.Tool, i.Rule, i.Message)
		}
	}
	if body.Len() > 0 {
		out.WriteByte('\n')
		out.WriteString(body.String())
	}
	return out.String()
}

func one(ctx context.Context, p *project.Project, name string) ([]Issue, error) {
	base, err := os.MkdirTemp("", "terra-"+name+"-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(base)
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(base, "proposal")
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	if err := tf.SnapshotForScan(p, dir, name != "terrascan"); err != nil {
		return nil, err
	}
	var args []string
	var report string
	var findingCode int
	switch name {
	case "tflint":
		args = []string{"--format=json", "--force", "--recursive"}
	case "trivy":
		args = []string{"config", "--quiet", "--skip-version-check", "--skip-check-update", "--format", "json", "."}
	case "checkov":
		args = []string{"-d", ".", "--framework", "terraform", "--quiet", "--compact", "--skip-download", "--skip-results-upload", "--download-external-modules", "false", "--soft-fail", "-o", "json"}
	case "tfsec":
		args = []string{"--no-module-downloads", "--format", "json", "--soft-fail", "."}
	case "terrascan":
		args = []string{"scan", "-i", "terraform", "-d", ".", "-o", "json"}
		if v := os.Getenv("TERRA_TERRASCAN_POLICIES"); v != "" {
			args = append(args, "-p", v)
		}
		findingCode = 3
	case "kics":
		report = filepath.Join(base, "results.json")
		args = []string{"scan", "--silent", "-t", "Terraform", "-p", ".", "--report-formats", "json", "-o", base, "--no-progress", "--ignore-on-exit", "results", "--disable-full-descriptions"}
		if assets := kicsAssets(); assets != "" {
			args = append(args, "-q", filepath.Join(assets, "queries"), "-b", filepath.Join(assets, "libraries"))
		} else {
			return nil, errors.New("set TERRA_KICS_ASSETS to the KICS assets folder")
		}
	case "gitleaks":
		report = filepath.Join(base, "secrets.json")
		args = []string{"dir", "--redact=100", "--no-banner", "--report-format", "json", "--report-path", report, "--exit-code", "0", "."}
	case "conftest":
		pol := filepath.Join(base, "main.rego")
		if err := os.WriteFile(pol, policy, 0600); err != nil {
			return nil, err
		}
		args = []string{"test", "--policy", pol, "--output", "json"}
		if custom := os.Getenv("TERRA_POLICY_DIR"); custom != "" {
			abs, err := filepath.Abs(custom)
			if err != nil {
				return nil, err
			}
			args = append(args, "--policy", abs)
		}
		err = filepath.WalkDir(dir, func(path string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if !d.IsDir() && strings.HasSuffix(path, ".tf") {
				args = append(args, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		findingCode = 1
	}
	const maxReport = 24 << 20
	raw, runErr := runner.Run(ctx, dir, []string{"TFLINT_NO_UPGRADE_CHECK=1", "CHECKPOINT_DISABLE=1"}, maxReport, name, args...)
	if runErr != nil {
		var exit *exec.ExitError
		if name == "terrascan" && errors.As(runErr, &exit) && exit.ExitCode() == 4 {
			return nil, errors.New("Terrascan could not parse every module. Its parser may reject modern Terraform syntax")
		}
		if !errors.As(runErr, &exit) || exit.ExitCode() != findingCode {
			return nil, fmt.Errorf("%s execution failed: %w", name, runErr)
		}
	}
	if report != "" {
		info, err := os.Lstat(report)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxReport {
			return nil, errors.New("missing or oversized scanner report")
		}
		raw, err = os.ReadFile(report)
		if err != nil {
			return nil, err
		}
	}
	issues, err := parse(name, raw)
	if err != nil {
		return nil, err
	}
	if runErr != nil && len(issues) == 0 {
		return nil, errors.New("scanner exited unsuccessfully without findings")
	}
	for i := range issues {
		item := &issues[i]
		item.File = strings.TrimLeft(strings.TrimPrefix(item.File, dir), "/")
		item.Severity = strings.ToUpper(item.Severity)
		if item.Severity == "" {
			item.Severity = "UNRATED"
		}
		item.Message = tf.Redact(strings.ReplaceAll(item.Message, dir, "."))
	}
	return issues, nil
}

func kicsAssets() string {
	if v := os.Getenv("TERRA_KICS_ASSETS"); v != "" {
		path, _ := filepath.Abs(v)
		return path
	}
	exe, _ := exec.LookPath("kics")
	real, _ := filepath.EvalSymlinks(exe)
	bin := filepath.Dir(real)
	for _, path := range []string{filepath.Join(bin, "assets"), filepath.Join(bin, "..", "share", "kics", "assets"), "/usr/share/kics/assets"} {
		if st, err := os.Stat(filepath.Join(path, "queries")); err == nil && st.IsDir() {
			return path
		}
	}
	return ""
}
