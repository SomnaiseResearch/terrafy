// Package scan runs Terraform security and lint scanners and merges their
// findings into one model. Each adapter was written against real output of
// the tool (trivy 0.67, checkov 3.2, tflint 0.61, KICS 2.1, tfsec 1.28,
// terrascan 1.19) and treats empty or malformed output as an error, never
// as a clean scan.
package scan

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
	"slices"
)

// Severity levels, highest first.
var severityRank = map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3, "info": 4}

// NormalizeSeverity maps tool severities to critical, high, medium, low or info.
func NormalizeSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "critical":
		return "critical"
	case "high", "error":
		return "high"
	case "medium", "moderate", "warning":
		return "medium"
	case "low", "notice":
		return "low"
	}
	return "info"
}

// AtLeast reports whether severity s is at least min.
func AtLeast(s, min string) bool {
	a, ok := severityRank[s]
	if !ok {
		a = 4
	}
	b, ok := severityRank[min]
	if !ok {
		b = 4
	}
	return a <= b
}

// Finding is one problem reported by one or more tools.
type Finding struct {
	Tool        string   `json:"tool"`
	RuleID      string   `json:"rule_id"`
	Title       string   `json:"title"`
	Severity    string   `json:"severity"`
	File        string   `json:"file"`
	Line        int      `json:"line"`
	EndLine     int      `json:"end_line,omitempty"`
	Resource    string   `json:"resource,omitempty"`
	Description string   `json:"description,omitempty"`
	Resolution  string   `json:"resolution,omitempty"`
	URL         string   `json:"url,omitempty"`
	Topic       string   `json:"topic,omitempty"`
	Also        []string `json:"also,omitempty"` // other tool:rule ids merged into this finding
	// Ratings holds each tool's own highest severity for a merged finding.
	Ratings map[string]string `json:"ratings,omitempty"`
}

// Scanner is one external tool.
type Scanner interface {
	Name() string
	// Binary is the executable looked up on PATH.
	Binary() string
	// DefaultOn reports whether the tool runs when nothing is configured.
	DefaultOn() bool
	Scan(ctx context.Context, bin, dir string, env Env) ([]Finding, error)
}

// Env carries shared settings for scanner runs.
type Env struct {
	CacheDir string
	Timeout  time.Duration
	// PolicyProfile and PolicyDirs configure the built-in policy engine.
	PolicyProfile string
	PolicyDirs    []string
	// IAMActions checks IAM action names against the AWS service
	// reference (cached under CacheDir).
	IAMActions bool
}

// All lists every supported scanner.
func All() []Scanner {
	return []Scanner{Policy{}, Trivy{}, Checkov{}, TFLint{}, KICS{}, TFSec{}, Terrascan{}}
}

// Report is the merged result of a scan.
type Report struct {
	Dir      string             `json:"dir"`
	Findings []Finding          `json:"findings"`
	Ran      []string           `json:"ran"`
	Missing  []string           `json:"missing,omitempty"`
	Errors   map[string]string  `json:"errors,omitempty"`
	Counts   map[string]int     `json:"counts"`
	Duration time.Duration      `json:"duration"`
	PerTool  map[string]int     `json:"per_tool"`
	Elapsed  map[string]float64 `json:"elapsed_seconds"`
	// Cached is set when the files did not change since an earlier scan
	// with the same scanners, whose report this is.
	Cached bool `json:"cached,omitempty"`
	// Expired are exceptions (terrafy:ignore with until=) whose date has
	// passed: their findings count again.
	Expired []string `json:"expired,omitempty"`
	// Compensated are findings the configuration answers in a way the
	// scanner does not know, with how.
	Compensated []string `json:"compensated,omitempty"`
}

// Clone returns a deep copy of the report, so a cached report cannot be
// changed through the copy handed out.
func (r *Report) Clone() *Report {
	c := *r
	c.Findings = make([]Finding, len(r.Findings))
	for i, f := range r.Findings {
		f.Also = append([]string(nil), f.Also...)
		if f.Ratings != nil {
			ratings := make(map[string]string, len(f.Ratings))
			for k, v := range f.Ratings {
				ratings[k] = v
			}
			f.Ratings = ratings
		}
		c.Findings[i] = f
	}
	c.Ran = append([]string(nil), r.Ran...)
	c.Missing = append([]string(nil), r.Missing...)
	copyMap := func(m map[string]int) map[string]int {
		out := make(map[string]int, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out
	}
	c.Counts, c.PerTool = copyMap(r.Counts), copyMap(r.PerTool)
	return &c
}

// Options select scanners.
type Options struct {
	// Only restricts to these tools (empty: configured or default set).
	Only     []string
	Enabled  []string
	Disabled []string
	Env      Env
}

// Select returns the scanners to run and which wanted ones are missing.
func Select(o Options) (run []Scanner, missing []string) {
	want := func(s Scanner) bool {
		name := s.Name()
		// [scanners] disabled wins, also over a list of scanners to run
		// (the gate and the scan tool always pass one).
		if contains(o.Disabled, name) {
			return false
		}
		if len(o.Only) > 0 {
			return contains(o.Only, name)
		}
		if len(o.Enabled) > 0 {
			return contains(o.Enabled, name)
		}
		return s.DefaultOn()
	}
	for _, s := range All() {
		if !want(s) {
			continue
		}
		if s.Binary() != "" {
			if _, err := exec.LookPath(s.Binary()); err != nil {
				missing = append(missing, s.Name())
				continue
			}
		}
		run = append(run, s)
	}
	return run, missing
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), s) {
			return true
		}
	}
	return false
}

// Installed lists installed scanners that run by default.
func Installed() []string {
	var out []string
	for _, s := range All() {
		if s.Binary() == "" {
			out = append(out, s.Name())
			continue
		}
		if _, err := exec.LookPath(s.Binary()); err == nil {
			out = append(out, s.Name())
		}
	}
	return out
}

// Run scans dir with the selected tools in parallel and merges findings.
func Run(ctx context.Context, dir string, o Options) *Report {
	start := time.Now()
	scanners, missing := Select(o)
	rep := &Report{Dir: dir, Missing: missing, Errors: map[string]string{}, Counts: map[string]int{}, PerTool: map[string]int{}, Elapsed: map[string]float64{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var all []Finding
	for _, s := range scanners {
		wg.Add(1)
		go func(s Scanner) {
			defer wg.Done()
			bin := ""
			if s.Binary() != "" {
				bin, _ = exec.LookPath(s.Binary())
			}
			t0 := time.Now()
			fs, err := s.Scan(ctx, bin, dir, o.Env)
			mu.Lock()
			defer mu.Unlock()
			rep.Elapsed[s.Name()] = time.Since(t0).Seconds()
			if err != nil {
				rep.Errors[s.Name()] = err.Error()
				return
			}
			rep.Ran = append(rep.Ran, s.Name())
			rep.PerTool[s.Name()] = len(fs)
			for i := range fs {
				fs[i].Tool = s.Name()
				calibrate(&fs[i])
				fs[i].File = relTo(dir, fs[i].File)
				if fs[i].Topic == "" {
					fs[i].Topic = topicOf(fs[i])
				}
			}
			all = append(all, fs...)
		}(s)
	}
	wg.Wait()
	sort.Strings(rep.Ran)
	// The scanners finish in any order, and Merge keeps the first finding
	// of a group as its primary: without a fixed order the same problem was
	// policy in one round and trivy in the next, which the gate called new.
	sortForMerge(all)
	rep.Findings = Merge(all)
	if in, err := policy.FromConfig(dir); err == nil {
		ignored := map[string][]string{}
		for _, r := range in.Resources {
			if len(r.Ignored) > 0 {
				ignored[r.Address] = r.Ignored
			}
			for _, e := range r.Expired {
				rep.Expired = append(rep.Expired, fmt.Sprintf("the exception for %s on %s ended on %s: fix the finding, or renew the exception with a new date and a reason",
					strings.Join(e.IDs, ", "), r.Address, e.Until))
			}
		}
		rep.Findings = ApplyIgnores(rep.Findings, ignored)
		rep.Findings, rep.Compensated = Compensate(rep.Findings, in)
	}
	for _, f := range rep.Findings {
		rep.Counts[f.Severity]++
	}
	rep.Duration = time.Since(start)
	return rep
}

func relTo(dir, file string) string {
	if file == "" {
		return file
	}
	file = strings.TrimPrefix(file, "./")
	if filepath.IsAbs(file) {
		if rel, err := filepath.Rel(dir, file); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
		// checkov reports paths relative to the scan root with a leading slash.
		if _, err := os.Stat(file); err != nil {
			return strings.TrimPrefix(file, "/")
		}
	}
	return filepath.Clean(file)
}

// topics groups equivalent checks of different tools.
var topics = []struct {
	name string
	re   *regexp.Regexp
}{
	// Specific topics first: "unrestricted ingress to SSH" is about SSH.
	{"ssh or rdp exposed", regexp.MustCompile(`(?i)\b(ssh|rdp)\b|port 22|port 3389`)},
	{"public network access", regexp.MustCompile(`(?i)0\.0\.0\.0|::/0|public ingress|ingress from|open to (the )?(internet|world)|unrestricted|any ip`)},
	{"encryption at rest", regexp.MustCompile(`(?i)encrypt|kms|cmk|customer.managed key|storage_encrypted|sse`)},
	{"encryption in transit", regexp.MustCompile(`(?i)tls|https|ssl|in transit|secure transfer`)},
	{"public storage access", regexp.MustCompile(`(?i)public access|public read|public acl|block public|publicly accessible|anonymous|uniform bucket`)},
	{"logging", regexp.MustCompile(`(?i)logging|access log|audit log|flow log`)},
	{"versioning", regexp.MustCompile(`(?i)versioning`)},
	{"wildcard IAM", regexp.MustCompile(`(?i)wildcard|\*:\*|"\*"|full admin|administrative privileges|iam.*\*`)},
	{"backup and retention", regexp.MustCompile(`(?i)backup|retention|point.in.time`)},
	{"deletion protection", regexp.MustCompile(`(?i)deletion protection|delete protection|termination protection`)},
	{"monitoring", regexp.MustCompile(`(?i)monitoring|insights|metrics|cloudwatch`)},
	{"multi az and redundancy", regexp.MustCompile(`(?i)multi.?az|zone redundan|replication`)},
}

// calibration lowers scanner ratings for configurations that are normal
// and usually intended. Blocking on them makes the agent bend the design it
// was asked for: in an evaluation run Terrafy spent 25 tool calls trying to
// take outbound internet access from a web server, because Trivy rates open
// egress critical and critical findings block.
var calibration = map[string]struct{ severity, note string }{
	"trivy:AVD-AWS-0104":  {"low", egressNote},
	"trivy:AVD-AZU-0051":  {"low", egressNote},
	"trivy:AVD-GCP-0035":  {"low", egressNote},
	"checkov:CKV_AWS_382": {"low", egressNote},
	// Outdated: AWS encrypts by default now.
	"trivy:AVD-AWS-0096": {"low", "SQS encrypts new queues with SQS-managed keys by default since October 2022; ask for a customer managed key only when the user needs one"},
	"trivy:AVD-AWS-0088": {"low", "S3 encrypts every new object with S3-managed keys since January 2023; ask for SSE-KMS only when the user needs it"},
	// Web entry points: HTTPS needs a certificate and a domain the user may
	// not have, so plain HTTP is a choice to raise, not an error to force
	// (an evaluation agent had to suppress it against an explicit request).
	"trivy:AVD-AWS-0054": {"high", "an HTTPS listener needs a certificate (ACM) and a domain; when the user has one, add HTTPS and redirect HTTP to it, otherwise say that the endpoint is unencrypted"},
	// An internet-facing load balancer is what a public web application is.
	"trivy:AVD-AWS-0053": {"low", "a public web application needs an internet-facing load balancer; make it internal only when the user wants a private service"},
}

const egressNote = "outbound internet access is normal for instances and functions that install packages or call APIs; restrict egress only when the user asks for it"

// calibrate applies the calibration table and keeps the original rating in
// the description.
func calibrate(f *Finding) {
	c, ok := calibration[f.Tool+":"+f.RuleID]
	if !ok || f.Severity == c.severity {
		return
	}
	note := fmt.Sprintf("Terrafy rates this %s (%s rates it %s): %s.", c.severity, f.Tool, f.Severity, c.note)
	f.Description = strings.TrimSpace(note + " " + f.Description)
	f.Severity = c.severity
}

// topicOf classifies by title only: descriptions often quote resource
// names (an instance called "unencrypted" is not an encryption finding).
func topicOf(f Finding) string {
	text := f.Title
	for _, t := range topics {
		if t.re.MatchString(text) {
			return t.name
		}
	}
	return ""
}

// Merge collapses findings of different tools that describe the same issue
// on the same resource, keeping the highest severity.
// sortForMerge puts findings in a fixed order before Merge, which keeps
// the first finding of a group as its primary.
func sortForMerge(all []Finding) {
	sort.SliceStable(all, func(i, j int) bool {
		if ri, rj := toolRank(all[i].Tool), toolRank(all[j].Tool); ri != rj {
			return ri < rj
		}
		if all[i].Tool != all[j].Tool {
			return all[i].Tool < all[j].Tool
		}
		if all[i].File != all[j].File {
			return all[i].File < all[j].File
		}
		if all[i].Line != all[j].Line {
			return all[i].Line < all[j].Line
		}
		return all[i].RuleID < all[j].RuleID
	})
}

// toolRank orders scanners for Merge: Terrafy's own pack first (its fix
// texts and suppressions), then the others.
func toolRank(tool string) int {
	switch tool {
	case "policy":
		return 0
	case "trivy":
		return 1
	case "checkov":
		return 2
	case "kics":
		return 3
	case "tflint":
		return 4
	}
	return 5
}

func Merge(in []Finding) []Finding {
	type key struct{ file, resource, topic string }
	var out []Finding
	index := map[key]int{}
	for _, f := range in {
		if f.Topic == "" || f.Resource == "" {
			out = append(out, f)
			continue
		}
		k := key{f.File, f.Resource, f.Topic}
		if f.Ratings == nil {
			f.Ratings = map[string]string{f.Tool: f.Severity}
		}
		if i, ok := index[k]; ok {
			cur := &out[i]
			if cur.Tool == f.Tool && cur.RuleID != f.RuleID {
				// Same tool, different rule: a distinct check, keep it.
				out = append(out, f)
				continue
			}
			cur.Also = append(cur.Also, f.Tool+":"+f.RuleID)
			if prev, ok := cur.Ratings[f.Tool]; !ok || severityRank[f.Severity] < severityRank[prev] {
				cur.Ratings[f.Tool] = f.Severity
			}
			if severityRank[f.Severity] < severityRank[cur.Severity] {
				cur.Severity = f.Severity
			}
			if cur.Resolution == "" {
				cur.Resolution = f.Resolution
			}
			if cur.URL == "" {
				cur.URL = f.URL
			}
			continue
		}
		index[k] = len(out)
		out = append(out, f)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if severityRank[out[i].Severity] != severityRank[out[j].Severity] {
			return severityRank[out[i].Severity] < severityRank[out[j].Severity]
		}
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out
}

// Filter keeps findings at or above min severity and, when files is not
// empty, only those in the given files (paths relative to the scan dir).
func Filter(fs []Finding, min string, files []string) []Finding {
	var out []Finding
	for _, f := range fs {
		if !AtLeast(f.Severity, min) {
			continue
		}
		if len(files) > 0 && !contains(files, f.File) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// FormatReport renders a report for a model.
func FormatReport(r *Report, max int) string {
	var b strings.Builder
	if len(r.Ran) == 0 {
		b.WriteString("No scanner ran.")
		if len(r.Missing) > 0 {
			fmt.Fprintf(&b, " Not installed: %s.", strings.Join(r.Missing, ", "))
		}
		for t, e := range r.Errors {
			fmt.Fprintf(&b, "\n%s failed: %s", t, e)
		}
		return b.String()
	}
	if r.Cached {
		b.WriteString("No file changed since the last scan with these scanners; this is its report.\n")
	}
	fmt.Fprintf(&b, "Scanned with %s in %s: %d findings (%d critical, %d high, %d medium, %d low).\n",
		strings.Join(r.Ran, ", "), r.Duration.Round(100*time.Millisecond), len(r.Findings),
		r.Counts["critical"], r.Counts["high"], r.Counts["medium"], r.Counts["low"])
	for t, e := range r.Errors {
		fmt.Fprintf(&b, "%s failed: %s\n", t, firstLines(e, 3))
	}
	for i, f := range r.Findings {
		if max > 0 && i == max {
			fmt.Fprintf(&b, "... %d more findings (lower severity)\n", len(r.Findings)-max)
			break
		}
		loc := f.File
		if f.Line > 0 {
			loc = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		fmt.Fprintf(&b, "[%s] %s %s: %s (%s %s", f.SeverityText(), loc, f.Resource, f.Title, f.Tool, f.RuleID)
		if len(f.Also) > 0 {
			fmt.Fprintf(&b, "; also %s", strings.Join(f.Also, ", "))
		}
		b.WriteString(")")
		if AtLeast(f.Severity, "high") && !f.ConfirmedAt("high") {
			b.WriteString(" [advisory: only one scanner rates it high; fix it only if it applies here]")
		}
		b.WriteString("\n")
		if f.Resolution != "" {
			fmt.Fprintf(&b, "    fix: %s\n", oneLine(f.Resolution, 200))
		}
	}
	for _, e := range r.Expired {
		fmt.Fprintf(&b, "Expired exception: %s\n", e)
	}
	for _, c := range r.Compensated {
		fmt.Fprintf(&b, "Left out as scanner noise: %s\n", c)
	}
	return b.String()
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n-3] + "..."
	}
	return s
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, " | ")
}

// run executes a scanner command and returns stdout, stderr and exit code.
func run(ctx context.Context, env Env, dir string, extraEnv []string, name string, args ...string) (string, string, int, error) {
	timeout := env.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	ownGroup(cmd)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	cmd.Env = append(cmd.Env, extraEnv...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if cctx.Err() == context.DeadlineExceeded {
		return out.String(), errb.String(), -1, fmt.Errorf("timed out after %s", timeout)
	}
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

// Confirmed reports whether a finding is strong enough to block the
// quality gate at its severity: critical findings, the built-in policy
// pack, TFLint correctness errors, or two scanners that agree. A single
// scanner's high rating is often a matter of taste (for example customer
// managed keys or a WAF in front of every load balancer).
func (f Finding) Confirmed() bool { return f.ConfirmedAt(f.Severity) }

// SeverityText is the severity, or each tool's own rating when the tools
// of a merged finding disagree ("high by trivy, medium by policy-pack").
func (f Finding) SeverityText() string {
	differ := false
	for _, sev := range f.Ratings {
		if sev != f.Severity {
			differ = true
		}
	}
	if !differ {
		return f.Severity
	}
	tools := make([]string, 0, len(f.Ratings))
	for t := range f.Ratings {
		tools = append(tools, t)
	}
	sort.Slice(tools, func(i, j int) bool {
		ri, rj := severityRank[f.Ratings[tools[i]]], severityRank[f.Ratings[tools[j]]]
		if ri != rj {
			return ri < rj
		}
		return tools[i] < tools[j]
	})
	parts := make([]string, len(tools))
	for i, t := range tools {
		name := t
		if name == "policy" {
			name = "policy-pack"
		}
		parts[i] = f.Ratings[t] + " by " + name
	}
	return strings.Join(parts, ", ")
}

// ConfirmedAt reports whether the evidence supports blocking at severity
// min: some tool rates it critical, the policy pack or TFLint rate it at
// least min themselves, or two tools do.
func (f Finding) ConfirmedAt(min string) bool {
	ratings := f.Ratings
	if len(ratings) == 0 {
		ratings = map[string]string{f.Tool: f.Severity}
	}
	agree := 0
	for tool, sev := range ratings {
		if sev == "critical" {
			return true
		}
		if !AtLeast(sev, min) {
			continue
		}
		if tool == "policy" || tool == "tflint" {
			return true
		}
		agree++
	}
	return agree >= 2
}

// IDs returns every rule id of a merged finding, without tool prefixes.
func (f Finding) IDs() []string {
	ids := []string{f.RuleID}
	for _, a := range f.Also {
		if i := strings.IndexByte(a, ':'); i >= 0 {
			a = a[i+1:]
		}
		ids = append(ids, a)
	}
	return ids
}

// Tools returns the distinct tools that reported a merged finding.
func (f Finding) Tools() []string {
	seen := map[string]bool{f.Tool: true}
	out := []string{f.Tool}
	for _, a := range f.Also {
		if i := strings.IndexByte(a, ':'); i > 0 && !seen[a[:i]] {
			seen[a[:i]] = true
			out = append(out, a[:i])
		}
	}
	return out
}

// ApplyIgnores drops merged findings that a terrafy:ignore:<id> comment on
// their resource accepts. Any rule id of the merged group works, so one
// reasoned suppression covers every scanner that reported the problem.
func ApplyIgnores(findings []Finding, ignored map[string][]string) []Finding {
	if len(ignored) == 0 {
		return findings
	}
	out := findings[:0:0]
	for _, f := range findings {
		// A group with an unsuppressible id (a secret in the code) stays,
		// whichever of its ids a comment names: the other scanners' ids
		// must not be a way around the rule.
		if slices.ContainsFunc(f.IDs(), policy.Unsuppressible) {
			out = append(out, f)
			continue
		}
		accepted := false
		for _, id := range ignored[f.Resource] {
			for _, fid := range f.IDs() {
				if strings.EqualFold(id, fid) && !policy.Unsuppressible(fid) {
					accepted = true
				}
			}
		}
		if !accepted {
			out = append(out, f)
		}
	}
	return out
}
