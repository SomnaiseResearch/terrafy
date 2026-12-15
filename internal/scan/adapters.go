package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

func trimErr(stderr string) string {
	stderr = strings.TrimSpace(stderr)
	if len(stderr) > 1500 {
		stderr = stderr[len(stderr)-1500:]
	}
	return stderr
}

// Trivy runs `trivy config`. Findings: .Results[].Misconfigurations[].
type Trivy struct{}

func (Trivy) Name() string    { return "trivy" }
func (Trivy) Binary() string  { return "trivy" }
func (Trivy) DefaultOn() bool { return true }

func (Trivy) Scan(ctx context.Context, bin, dir string, env Env) ([]Finding, error) {
	args := []string{"config", "--format", "json", "--quiet", "--skip-version-check", "--disable-telemetry"}
	if env.CacheDir != "" {
		args = append(args, "--cache-dir", filepath.Join(env.CacheDir, "trivy"))
	}
	args = append(args, dir)
	stdout, stderr, code, err := run(ctx, env, dir, nil, bin, args...)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Results []struct {
			Target            string `json:"Target"`
			Misconfigurations []struct {
				ID            string `json:"ID"`
				AVDID         string `json:"AVDID"`
				Title         string `json:"Title"`
				Description   string `json:"Description"`
				Message       string `json:"Message"`
				Resolution    string `json:"Resolution"`
				Severity      string `json:"Severity"`
				PrimaryURL    string `json:"PrimaryURL"`
				Status        string `json:"Status"`
				CauseMetadata struct {
					Resource  string `json:"Resource"`
					StartLine int    `json:"StartLine"`
					EndLine   int    `json:"EndLine"`
				} `json:"CauseMetadata"`
			} `json:"Misconfigurations"`
		} `json:"Results"`
	}
	if strings.TrimSpace(stdout) == "" || json.Unmarshal([]byte(stdout), &doc) != nil {
		return nil, fmt.Errorf("no JSON output (exit %d): %s", code, trimErr(stderr))
	}
	var out []Finding
	for _, r := range doc.Results {
		for _, m := range r.Misconfigurations {
			if m.Status != "" && m.Status != "FAIL" {
				continue
			}
			id := m.AVDID
			if id == "" {
				id = m.ID
			}
			out = append(out, Finding{
				RuleID:      id,
				Title:       m.Title,
				Severity:    NormalizeSeverity(m.Severity),
				File:        r.Target,
				Line:        m.CauseMetadata.StartLine,
				EndLine:     m.CauseMetadata.EndLine,
				Resource:    m.CauseMetadata.Resource,
				Description: firstNonEmpty(m.Message, m.Description),
				Resolution:  withHint(id, m.Resolution),
				URL:         m.PrimaryURL,
			})
		}
	}
	return out, nil
}

// trivyHints make vague Trivy resolutions exact, for checks where agents
// lost time guessing what passes. Each hint was verified against Trivy.
var trivyHints = map[string]string{
	// Trivy 0.67 passes only the unquoted literal; "TRUE" and "true" fail
	// the check although Google Cloud reads them the same way.
	"AVD-GCP-0030": `Set metadata = { block-project-ssh-keys = true } with an unquoted true: Trivy does not accept "TRUE" or "true" in quotes, although Google Cloud reads them the same way.`,
	"AVD-AWS-0028": `Add metadata_options { http_tokens = "required" } to the instance or launch template.`,
	"AVD-AWS-0131": `Add root_block_device { encrypted = true } (and encrypted = true on every ebs_block_device).`,
}

func withHint(id, resolution string) string {
	if h, ok := trivyHints[id]; ok {
		if resolution == "" {
			return h
		}
		return resolution + ". " + h
	}
	return resolution
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// Checkov runs `checkov -d`. Findings: .results.failed_checks[], or an
// array of such reports when several frameworks produced results. Without a
// platform API key checkov reports no severity, so one is inferred.
type Checkov struct{}

func (Checkov) Name() string    { return "checkov" }
func (Checkov) Binary() string  { return "checkov" }
func (Checkov) DefaultOn() bool { return true }

type checkovReport struct {
	CheckType string `json:"check_type"`
	Results   struct {
		FailedChecks []struct {
			CheckID       string  `json:"check_id"`
			CheckName     string  `json:"check_name"`
			Severity      *string `json:"severity"`
			FilePath      string  `json:"file_path"`
			FileAbsPath   string  `json:"file_abs_path"`
			FileLineRange []int   `json:"file_line_range"`
			Resource      string  `json:"resource"`
			Guideline     *string `json:"guideline"`
		} `json:"failed_checks"`
	} `json:"results"`
}

func (Checkov) Scan(ctx context.Context, bin, dir string, env Env) ([]Finding, error) {
	if _, err := os.Stat(dir); err != nil {
		return nil, err
	}
	stdout, stderr, code, err := run(ctx, env, dir, []string{"CKV_SKIP_PACKAGE_UPDATE_CHECK=true", "LOG_LEVEL=ERROR"},
		bin, "-d", dir, "--framework", "terraform", "-o", "json", "--quiet", "--skip-download", "--compact")
	if err != nil {
		return nil, err
	}
	stdout = strings.TrimSpace(stdout)
	if stdout == "" {
		return nil, fmt.Errorf("no output (exit %d): %s", code, trimErr(stderr))
	}
	var reports []checkovReport
	if strings.HasPrefix(stdout, "[") {
		if err := json.Unmarshal([]byte(stdout), &reports); err != nil {
			return nil, fmt.Errorf("parse output: %w", err)
		}
	} else {
		var one checkovReport
		if err := json.Unmarshal([]byte(stdout), &one); err != nil {
			// "--quiet" prints {"passed":0,...} summaries without results when clean.
			var summary map[string]any
			if json.Unmarshal([]byte(stdout), &summary) == nil {
				return nil, nil
			}
			return nil, fmt.Errorf("parse output: %w", err)
		}
		reports = []checkovReport{one}
	}
	var out []Finding
	for _, r := range reports {
		for _, c := range r.Results.FailedChecks {
			f := Finding{
				RuleID:   c.CheckID,
				Title:    c.CheckName,
				File:     c.FilePath,
				Resource: c.Resource,
			}
			if c.FileAbsPath != "" {
				f.File = c.FileAbsPath
			}
			if len(c.FileLineRange) > 0 {
				f.Line = c.FileLineRange[0]
			}
			if len(c.FileLineRange) > 1 {
				f.EndLine = c.FileLineRange[1]
			}
			if c.Severity != nil && *c.Severity != "" {
				f.Severity = NormalizeSeverity(*c.Severity)
			} else {
				f.Severity = inferSeverity(c.CheckName)
			}
			if c.Guideline != nil {
				f.URL = *c.Guideline
			}
			out = append(out, f)
		}
	}
	return out, nil
}

// inferSeverity grades a check by what it protects against when the tool
// does not report a severity.
func inferSeverity(title string) string {
	t := strings.ToLower(title)
	// Checkov reports no severity without its platform. Only a few kinds of
	// checks are high on their own: open admin ports, secrets in code and
	// full administrative IAM. Everything else is a matter of context, so
	// the policy pack or a second scanner has to confirm it.
	switch {
	case (strings.Contains(t, "0.0.0.0") || strings.Contains(t, "::/0")) && (strings.Contains(t, "22") || strings.Contains(t, "3389") || strings.Contains(t, "ssh") || strings.Contains(t, "rdp")):
		return "high"
	case strings.Contains(t, "hardcoded") || strings.Contains(t, "hard-coded") || strings.Contains(t, "secret") && strings.Contains(t, "plain"):
		return "high"
	case strings.Contains(t, "full administrative") || strings.Contains(t, "\"*:*\"") || strings.Contains(t, "admin privileges"):
		return "high"
	case strings.Contains(t, "public") || strings.Contains(t, "encrypt") || strings.Contains(t, "tls") || strings.Contains(t, "https") ||
		strings.Contains(t, "kms") || strings.Contains(t, "iam") || strings.Contains(t, "privilege") || strings.Contains(t, "0.0.0.0"):
		return "medium"
	}
	return "low"
}

// TFLint runs tflint in the module directory. Findings: .issues[].
type TFLint struct{}

func (TFLint) Name() string    { return "tflint" }
func (TFLint) Binary() string  { return "tflint" }
func (TFLint) DefaultOn() bool { return true }

func (TFLint) Scan(ctx context.Context, bin, dir string, env Env) ([]Finding, error) {
	// tflint's plugin socket path must stay under 104 bytes on macOS, which
	// long TMPDIR values exceed.
	args := []string{"--format", "json", "--force"}
	if !hasOwnTFLintConfig(dir) {
		if cfg := managedTFLintConfig(ctx, bin, dir, env); cfg != "" {
			args = append(args, "--config", cfg)
		}
	}
	stdout, stderr, code, err := run(ctx, env, dir, []string{"TMPDIR=/tmp"}, bin, args...)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Issues []struct {
			Rule struct {
				Name     string `json:"name"`
				Severity string `json:"severity"`
				Link     string `json:"link"`
			} `json:"rule"`
			Message string `json:"message"`
			Range   struct {
				Filename string `json:"filename"`
				Start    struct {
					Line int `json:"line"`
				} `json:"start"`
				End struct {
					Line int `json:"line"`
				} `json:"end"`
			} `json:"range"`
		} `json:"issues"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if strings.TrimSpace(stdout) == "" || json.Unmarshal([]byte(stdout), &doc) != nil {
		return nil, fmt.Errorf("no JSON output (exit %d): %s", code, trimErr(stderr+stdout))
	}
	if len(doc.Errors) > 0 && len(doc.Issues) == 0 {
		var msgs []string
		for _, e := range doc.Errors {
			msgs = append(msgs, e.Message)
		}
		msg := strings.Join(msgs, "; ")
		if strings.Contains(msg, "plugin") {
			msg += " (run tflint --init to install the configured plugins)"
		}
		return nil, fmt.Errorf("%s", msg)
	}
	var out []Finding
	for _, i := range doc.Issues {
		out = append(out, Finding{
			RuleID:   i.Rule.Name,
			Title:    i.Message,
			Severity: NormalizeSeverity(i.Rule.Severity),
			File:     filepath.Join(dir, i.Range.Filename),
			Line:     i.Range.Start.Line,
			EndLine:  i.Range.End.Line,
			URL:      i.Rule.Link,
			Topic:    "lint",
		})
	}
	return out, nil
}

var kicsKeyRE = regexp.MustCompile(`^([a-z0-9_]+)\[([^\]{}]+)\]`)

// KICS runs `kics scan` and reads the JSON report file it writes.
// Findings: .queries[].files[].
type KICS struct{}

func (KICS) Name() string    { return "kics" }
func (KICS) Binary() string  { return "kics" }
func (KICS) DefaultOn() bool { return true }

// kicsQueries finds the query library: KICS_QUERIES_PATH, the Homebrew
// share directory, or assets next to the binary.
func kicsQueries(bin string) string {
	if p := os.Getenv("KICS_QUERIES_PATH"); p != "" {
		return p
	}
	real, err := filepath.EvalSymlinks(bin)
	if err != nil {
		real = bin
	}
	base := filepath.Dir(real)
	for _, c := range []string{
		filepath.Join(base, "..", "share", "kics", "assets", "queries"),
		filepath.Join(base, "assets", "queries"),
		filepath.Join(filepath.Dir(bin), "..", "opt", "kics", "share", "kics", "assets", "queries"),
	} {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return filepath.Clean(c)
		}
	}
	return ""
}

// kicsMu serializes KICS runs: several instances at once were seen to
// hang without using CPU until their timeout.
var kicsMu sync.Mutex

func (KICS) Scan(ctx context.Context, bin, dir string, env Env) ([]Finding, error) {
	kicsMu.Lock()
	defer kicsMu.Unlock()
	outDir, err := os.MkdirTemp("", "terrafy-kics-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(outDir)
	args := []string{"scan", "-p", ".", "-t", "Terraform", "-o", outDir, "--output-name", "kics", "--report-formats", "json", "--no-progress", "--disable-full-descriptions", "--ignore-on-exit", "results"}
	if q := kicsQueries(bin); q != "" {
		args = append(args, "-q", q)
	}
	_, stderr, code, err := run(ctx, env, dir, nil, bin, args...)
	if err != nil {
		return nil, err
	}
	data, rerr := os.ReadFile(filepath.Join(outDir, "kics.json"))
	if rerr != nil {
		return nil, fmt.Errorf("no report (exit %d): %s", code, trimErr(stderr))
	}
	var doc struct {
		Queries []struct {
			QueryName   string `json:"query_name"`
			QueryID     string `json:"query_id"`
			QueryURL    string `json:"query_url"`
			Severity    string `json:"severity"`
			Category    string `json:"category"`
			Description string `json:"description"`
			Files       []struct {
				FileName      string `json:"file_name"`
				Line          int    `json:"line"`
				ResourceType  string `json:"resource_type"`
				ResourceName  string `json:"resource_name"`
				SearchKey     string `json:"search_key"`
				ExpectedValue string `json:"expected_value"`
				ActualValue   string `json:"actual_value"`
			} `json:"files"`
		} `json:"queries"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse report: %w", err)
	}
	var out []Finding
	for _, q := range doc.Queries {
		for _, f := range q.Files {
			// Account-level checks without a resource are noise in a
			// module scan (they fire on every file, even of other clouds).
			if f.ResourceType == "" || f.ResourceType == "n/a" {
				continue
			}
			res := f.ResourceType + "." + f.ResourceName
			// resource_name is the name attribute; the block label is in the search key.
			if m := kicsKeyRE.FindStringSubmatch(f.SearchKey); m != nil {
				res = m[1] + "." + m[2]
			}
			out = append(out, Finding{
				RuleID:      q.QueryID,
				Title:       q.QueryName,
				Severity:    NormalizeSeverity(q.Severity),
				File:        filepath.Join(dir, f.FileName),
				Line:        f.Line,
				Resource:    res,
				Description: firstNonEmpty(f.ActualValue, q.Description),
				Resolution:  f.ExpectedValue,
				URL:         q.QueryURL,
			})
		}
	}
	return out, nil
}

// TFSec runs the deprecated tfsec (superseded by trivy). Off by default.
type TFSec struct{}

func (TFSec) Name() string    { return "tfsec" }
func (TFSec) Binary() string  { return "tfsec" }
func (TFSec) DefaultOn() bool { return false }

func (TFSec) Scan(ctx context.Context, bin, dir string, env Env) ([]Finding, error) {
	stdout, stderr, code, err := run(ctx, env, dir, nil, bin, dir, "--format", "json", "--no-module-downloads", "--soft-fail", "--no-color")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Results []struct {
			RuleID      string   `json:"rule_id"`
			LongID      string   `json:"long_id"`
			Description string   `json:"rule_description"`
			Severity    string   `json:"severity"`
			Resource    string   `json:"resource"`
			Resolution  string   `json:"resolution"`
			Links       []string `json:"links"`
			Location    struct {
				Filename  string `json:"filename"`
				StartLine int    `json:"start_line"`
				EndLine   int    `json:"end_line"`
			} `json:"location"`
		} `json:"results"`
	}
	start := strings.Index(stdout, "{")
	if start < 0 || json.Unmarshal([]byte(stdout[start:]), &doc) != nil {
		return nil, fmt.Errorf("no JSON output (exit %d): %s", code, trimErr(stdout+stderr))
	}
	var out []Finding
	for _, r := range doc.Results {
		f := Finding{RuleID: r.RuleID, Title: r.Description, Severity: NormalizeSeverity(r.Severity), File: r.Location.Filename,
			Line: r.Location.StartLine, EndLine: r.Location.EndLine, Resource: r.Resource, Resolution: r.Resolution}
		if len(r.Links) > 0 {
			f.URL = r.Links[0]
		}
		out = append(out, f)
	}
	return out, nil
}

// Terrascan is archived (November 2025) and can hang offline; off by default.
type Terrascan struct{}

func (Terrascan) Name() string    { return "terrascan" }
func (Terrascan) Binary() string  { return "terrascan" }
func (Terrascan) DefaultOn() bool { return false }

func (Terrascan) Scan(ctx context.Context, bin, dir string, env Env) ([]Finding, error) {
	stdout, stderr, code, err := run(ctx, env, dir, nil, bin, "scan", "-d", dir, "-i", "terraform", "-o", "json")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Results struct {
			Violations []struct {
				RuleName     string `json:"rule_name"`
				RuleID       string `json:"rule_id"`
				Description  string `json:"description"`
				Severity     string `json:"severity"`
				ResourceName string `json:"resource_name"`
				ResourceType string `json:"resource_type"`
				File         string `json:"file"`
				Line         int    `json:"line"`
			} `json:"violations"`
		} `json:"results"`
	}
	if strings.TrimSpace(stdout) == "" || json.Unmarshal([]byte(stdout), &doc) != nil {
		return nil, fmt.Errorf("no JSON output (exit %d): %s", code, trimErr(stderr))
	}
	var out []Finding
	for _, v := range doc.Results.Violations {
		out = append(out, Finding{RuleID: v.RuleID, Title: v.Description, Severity: NormalizeSeverity(v.Severity), File: filepath.Join(dir, v.File),
			Line: v.Line, Resource: v.ResourceType + "." + v.ResourceName})
	}
	return out, nil
}

// Available reports whether a scanner binary is installed.
func Available(name string) bool {
	for _, s := range All() {
		if s.Name() == name {
			_, err := exec.LookPath(s.Binary())
			return err == nil
		}
	}
	return false
}
