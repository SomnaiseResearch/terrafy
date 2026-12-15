package policy

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
)

//go:embed rules/*.rego
var rulesFS embed.FS

// Finding is one policy violation.
type Finding struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	Profile  string `json:"profile"`
	Address  string `json:"address"`
	Type     string `json:"type"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Fix      string `json:"fix"`
	// Reference names the benchmark control the rule follows, when verified.
	Reference string `json:"reference,omitempty"`
}

// Engine evaluates the built-in pack and custom Rego.
type Engine struct {
	query rego.PreparedEvalQuery
}

var (
	defaultOnce sync.Once
	defaultEng  *Engine
	defaultErr  error
)

// Default returns the engine with the built-in pack only (compiled once).
func Default(ctx context.Context) (*Engine, error) {
	defaultOnce.Do(func() { defaultEng, defaultErr = New(ctx, nil) })
	return defaultEng, defaultErr
}

// New compiles the built-in rules plus .rego files from extra directories.
// Custom rules use the same contract: a package below terrafy.rules with a
// findings set of objects (see rules/lib.rego for the finding helper).
func New(ctx context.Context, extraDirs []string) (*Engine, error) {
	opts := []func(*rego.Rego){rego.Query("data.terrafy.rules"), rego.Capabilities(sandboxed())}
	err := fs.WalkDir(rulesFS, "rules", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".rego") {
			return err
		}
		src, err := rulesFS.ReadFile(path)
		if err != nil {
			return err
		}
		opts = append(opts, rego.Module("builtin/"+path, string(src)))
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, dir := range extraDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".rego") || strings.HasSuffix(e.Name(), "_test.rego") {
				continue
			}
			src, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				return nil, err
			}
			opts = append(opts, rego.Module(filepath.Join(dir, e.Name()), string(src)))
		}
	}
	q, err := rego.New(opts...).PrepareForEval(ctx)
	if err != nil {
		return nil, fmt.Errorf("compile policies: %w", err)
	}
	return &Engine{query: q}, nil
}

// Eval runs the policies. profile "baseline" keeps only baseline rules,
// "cis" (or "all") keeps every rule, "off" returns nothing. Findings that
// a terrafy:ignore comment accepts are left out.
func (e *Engine) Eval(ctx context.Context, in *Input, profile string) ([]Finding, error) {
	return e.eval(ctx, in, profile, true)
}

// EvalWithIgnored is Eval without the terrafy:ignore comments. The scanner
// uses it: scan.Run merges these findings with those of the other tools
// before it applies the comments to whole groups (scan.ApplyIgnores), so a
// comment with the pack's rule id also accepts what trivy or checkov
// report about the same problem.
func (e *Engine) EvalWithIgnored(ctx context.Context, in *Input, profile string) ([]Finding, error) {
	return e.eval(ctx, in, profile, false)
}

func (e *Engine) eval(ctx context.Context, in *Input, profile string, applyIgnores bool) ([]Finding, error) {
	if profile == "off" {
		return nil, nil
	}
	data, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	rs, err := e.query.Eval(ctx, rego.EvalInput(doc))
	if err != nil {
		return nil, err
	}
	ignored := map[string]map[string]bool{}
	for _, r := range in.Resources {
		for _, id := range r.Ignored {
			if ignored[r.Address] == nil {
				ignored[r.Address] = map[string]bool{}
			}
			ignored[r.Address][id] = true
		}
	}
	var out []Finding
	seen := map[string]bool{}
	for _, res := range rs {
		for _, ex := range res.Expressions {
			collect(ex.Value, func(f Finding) {
				if profile == "baseline" && f.Profile != "baseline" {
					return
				}
				if applyIgnores && ignored[f.Address][f.ID] && !Unsuppressible(f.ID) {
					return
				}
				key := f.ID + "|" + f.Address + "|" + f.Title
				if seen[key] {
					return
				}
				seen[key] = true
				if ref, ok := References[f.ID]; ok {
					f.Reference = ref
				}
				out = append(out, f)
			})
		}
	}
	rank := map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}
	sort.Slice(out, func(i, j int) bool {
		if rank[out[i].Severity] != rank[out[j].Severity] {
			return rank[out[i].Severity] < rank[out[j].Severity]
		}
		return out[i].Address+out[i].ID < out[j].Address+out[j].ID
	})
	return out, nil
}

// collect walks data.terrafy.rules.* and gathers findings sets.
func collect(v any, fn func(Finding)) {
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	for k, child := range m {
		if k == "findings" {
			items, _ := child.([]any)
			for _, it := range items {
				data, err := json.Marshal(it)
				if err != nil {
					continue
				}
				var f Finding
				if json.Unmarshal(data, &f) == nil && f.ID != "" {
					fn(f)
				}
			}
			continue
		}
		collect(child, fn)
	}
}

// EvalDeny compiles a Rego module together with the policy helpers
// (data.terrafy.lib) and returns the messages in data.terrafy.eval.deny.
// Evaluations use it to check that generated code does what a task asked.
func EvalDeny(ctx context.Context, in *Input, modules ...string) ([]string, error) {
	lib, err := rulesFS.ReadFile("rules/lib.rego")
	if err != nil {
		return nil, err
	}
	opts := []func(*rego.Rego){rego.Query("data.terrafy.eval.deny"), rego.Capabilities(sandboxed()), rego.Module("lib.rego", string(lib))}
	for i, m := range modules {
		opts = append(opts, rego.Module(fmt.Sprintf("module%d.rego", i), m))
	}
	q, err := rego.New(opts...).PrepareForEval(ctx)
	if err != nil {
		return nil, fmt.Errorf("compile intent: %w", err)
	}
	data, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	rs, err := q.Eval(ctx, rego.EvalInput(doc))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rs {
		for _, ex := range r.Expressions {
			items, _ := ex.Value.([]any)
			for _, it := range items {
				out = append(out, fmt.Sprint(it))
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// sandboxed returns OPA capabilities without builtins that reach the
// network or the runtime, so a policy file cannot leak data while scanning.
func sandboxed() *ast.Capabilities {
	caps := ast.CapabilitiesForThisVersion()
	blocked := map[string]bool{"http.send": true, "net.lookup_ip_addr": true, "opa.runtime": true, "net.cidr_expand": false}
	var keep []*ast.Builtin
	for _, b := range caps.Builtins {
		if !blocked[b.Name] {
			keep = append(keep, b)
		}
	}
	caps.Builtins = keep
	return caps
}

// Unsuppressible reports rules that a terrafy:ignore comment cannot
// accept: secrets in code are never an intended trade-off.
func Unsuppressible(id string) bool { return strings.HasPrefix(strings.ToUpper(id), "TFY-GEN-") }

// References maps rule ids to the CIS Foundations Benchmark controls they
// implement. Each provider is pinned to the newest version whose numbering
// two independent sources confirm: AWS 5.0.0 (AWS Security Hub and the
// Prowler compliance mapping), Azure 2.0.0 (Microsoft Learn and Prowler)
// and GCP 3.0 (Security Command Center and Prowler). Exceptions name their
// version and are confirmed by Prowler alone; docs/policies.md lists the
// IDs of newer benchmark versions and the sources. Rules without an entry
// are good practice that no verified CIS control covers.
var References = map[string]string{
	"TFY-AWS-001": "CIS AWS 5.0.0 5.3, 5.4",
	"TFY-AWS-002": "CIS AWS 5.0.0 5.5",
	"TFY-AWS-003": "CIS AWS 5.0.0 3.7",
	"TFY-AWS-005": "CIS AWS 5.0.0 2.2.1",
	"TFY-AWS-006": "CIS AWS 5.0.0 2.2.3",
	"TFY-AWS-007": "CIS AWS 5.0.0 2.1.4",
	"TFY-AWS-008": "CIS AWS 5.0.0 2.1.4",
	"TFY-AWS-009": "CIS AWS 5.0.0 2.1.1",
	"TFY-AWS-011": "CIS AWS 5.0.0 3.1",
	"TFY-AWS-012": "CIS AWS 5.0.0 3.2",
	"TFY-AWS-013": "CIS AWS 5.0.0 3.5",
	"TFY-AWS-014": "CIS AWS 5.0.0 3.6",
	"TFY-AWS-015": "CIS AWS 5.0.0 1.7",
	"TFY-AWS-016": "CIS AWS 5.0.0 1.8",
	"TFY-AWS-017": "CIS AWS 5.0.0 1.15",
	"TFY-AWS-018": "CIS AWS 5.0.0 5.7",
	"TFY-AWS-019": "CIS AWS 5.0.0 2.3.1",
	"TFY-AWS-020": "CIS AWS 5.0.0 5.1.1",
	"TFY-AZ-001":  "CIS Azure 2.0.0 3.1",
	"TFY-AZ-002":  "CIS Azure 2.0.0 3.15",
	"TFY-AZ-003":  "CIS Azure 2.0.0 3.7",
	"TFY-AZ-004":  "CIS Azure 2.0.0 3.8",
	"TFY-AZ-005":  "CIS Azure 2.0.0 8.5",
	"TFY-AZ-006":  "CIS Azure 2.0.0 6.1, 6.2",
	"TFY-AZ-007":  "CIS Azure 2.0.0 4.1.2",
	"TFY-AZ-009":  "CIS Azure 2.0.0 9.2",
	"TFY-AZ-010":  "CIS Azure 2.0.0 9.3",
	"TFY-AZ-011":  "CIS Azure 3.0.0 5.2.1",
	"TFY-AZ-012":  "CIS Azure 2.0.0 4.1.2",
	"TFY-GCP-001": "CIS GCP 3.0 5.2",
	"TFY-GCP-002": "CIS GCP 3.0 5.1 (prevention)",
	"TFY-GCP-003": "CIS GCP 3.0 5.1",
	"TFY-GCP-004": "CIS GCP 3.0 3.6, 3.7",
	"TFY-GCP-005": "CIS GCP 3.0 6.5",
	"TFY-GCP-006": "CIS GCP 3.0 6.4",
	"TFY-GCP-007": "CIS GCP 3.0 4.2",
	"TFY-GCP-008": "CIS GCP 3.0 4.4",
	"TFY-GCP-009": "CIS GCP 3.0 4.8",
	"TFY-GCP-010": "CIS GCP 3.0 1.10",
	"TFY-GCP-011": "CIS GCP 3.0 3.8",
	"TFY-GCP-012": "CIS GCP 3.0 7.1",
	"TFY-GCP-013": "CIS GCP 3.0 6.6",
}
