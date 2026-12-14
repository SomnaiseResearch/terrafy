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
// "cis" (or "all") keeps every rule, "off" returns nothing.
func (e *Engine) Eval(ctx context.Context, in *Input, profile string) ([]Finding, error) {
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
				if ignored[f.Address][f.ID] {
					return
				}
				key := f.ID + "|" + f.Address + "|" + f.Title
				if seen[key] {
					return
				}
				seen[key] = true
				f.Reference = References[f.ID]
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

// References maps rule ids to the benchmark controls they follow. Only
// verified mappings are listed.
var References = map[string]string{}
