// Package policy embeds audited Rego modules. No plan is sent to a service
// or written to disk. Only criteria identifiers cross the reporting boundary.
package policy

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"

	"time"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
)

//go:embed aws/*.rego aws/catalog.json
var source embed.FS

type control struct {
	ID       string
	Package  string
	Severity string
	Triggers []string
	Criteria []string
}

type Result struct {
	Cloud    string   `json:"cloud"`
	ID       string   `json:"id"`
	Severity string   `json:"severity"`
	Status   string   `json:"status"`
	Score    int      `json:"score"`
	Criteria []string `json:"failed_criteria"`
}

type engine struct {
	compiler *ast.Compiler
	controls []control
	cache    sync.Map
}

var load = sync.OnceValues(func() (*engine, error) {
	files, err := source.ReadDir("aws")
	if err != nil {
		return nil, err
	}
	modules := map[string]string{}
	e := new(engine)
	for _, file := range files {
		b, err := source.ReadFile("aws/" + file.Name())
		if err != nil {
			return nil, err
		}
		if filepath.Ext(file.Name()) == ".rego" {
			modules[file.Name()] = string(b)
		} else if err := json.Unmarshal(b, &e.controls); err != nil {
			return nil, err
		}
	}
	if len(e.controls) != 80 || len(modules) != len(e.controls) {
		return nil, errors.New("incomplete AWS policy catalog")
	}
	e.compiler, err = ast.CompileModules(modules)
	if err != nil {
		return nil, fmt.Errorf("compile bundled policies: %w", err)
	}
	return e, nil
})

func (e *engine) evaluate(ctx context.Context, c control, resources []any) (Result, error) {
	fail := fmt.Errorf("could not evaluate embedded control %s", c.ID)
	cached, ok := e.cache.Load(c.ID)
	if !ok {
		q := fmt.Sprintf(`{"valid":data.%[1]s.valid,"score":data.%[1]s.score,"failed":[x.check | x := data.%[1]s.violations[_]]}`, c.Package)
		prepared, err := rego.New(rego.Compiler(e.compiler), rego.Query(q)).PrepareForEval(ctx)
		if err != nil {
			return Result{}, fail
		}
		cached, _ = e.cache.LoadOrStore(c.ID, prepared)
	}
	rows, err := cached.(rego.PreparedEvalQuery).Eval(ctx, rego.EvalInput(map[string]any{"resource_changes": resources}))
	if err != nil || len(rows) != 1 || len(rows[0].Expressions) != 1 {
		return Result{}, fail
	}
	var out struct {
		Valid  *bool
		Score  *int
		Failed []string
	}
	b, err := json.Marshal(rows[0].Expressions[0].Value)
	if err != nil || json.Unmarshal(b, &out) != nil || out.Valid == nil || out.Score == nil || out.Failed == nil {
		return Result{}, fail
	}
	status := "fail"
	if *out.Valid {
		status = "pass"
	}
	return Result{"aws", c.ID, c.Severity, status, *out.Score, out.Failed}, nil
}

func applies(c control, types map[string]bool) bool {
	for _, t := range c.Triggers {
		if t == "*" || types[t] {
			return true
		}
	}
	return false
}

// Guidance exposes field-level criteria before the first plan is available.
func Guidance(typ string) (string, error) {
	var b strings.Builder
	if strings.HasPrefix(typ, "aws_") {
		e, err := load()
		if err != nil {
			return "", err
		}
		for _, c := range e.controls {
			if applies(c, map[string]bool{typ: true}) {
				fmt.Fprintf(&b, "AWS %s [%s] %s\n", c.ID, c.Severity, strings.Join(c.Criteria, ", "))
			}
		}
	}
	for _, c := range extra {
		if c.typ == typ {
			fmt.Fprintf(&b, "%s [%s] %s\n", c.id, c.severity, c.name)
		}
	}
	if b.Len() == 0 {
		return "No matching built-in controls. Check the provider documentation.", nil
	}
	return b.String(), nil
}

func hasUnknown(v any) bool {
	switch m := v.(type) {
	case bool:
		return m
	case map[string]any:
		for _, x := range m {
			if hasUnknown(x) {
				return true
			}
		}
	case []any:
		for _, x := range m {
			if hasUnknown(x) {
				return true
			}
		}
	}
	return false
}

func Evaluate(ctx context.Context, r io.Reader) ([]Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	const limit = 64 << 20
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(raw) > limit {
		return nil, errors.New("unreadable plan or over 64 MiB")
	}
	var plan struct {
		Format   string           `json:"format_version"`
		Changes  []map[string]any `json:"resource_changes"`
		Errored  bool
		Complete *bool
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&plan) != nil || dec.Decode(new(any)) != io.EOF || !strings.HasPrefix(plan.Format, "1.") || plan.Changes == nil || plan.Errored || plan.Complete != nil && !*plan.Complete {
		return nil, errors.New("expected a complete, successful terraform show -json plan (format 1.x)")
	}
	types := map[string]bool{}
	unknown := map[string]bool{}
	var aws []any
	results := []Result{}
	for _, rc := range plan.Changes {
		typ, _ := rc["type"].(string)
		change, _ := rc["change"].(map[string]any)
		actions, _ := change["actions"].([]any)
		if typ == "" || len(actions) == 0 {
			return nil, errors.New("invalid resource change")
		}
		if rc["mode"] == "data" || len(actions) == 1 && (actions[0] == "delete" || actions[0] == "forget") {
			continue
		}
		after, ok := change["after"].(map[string]any)
		if !ok {
			return nil, errors.New("missing proposed values for managed resource")
		}
		if strings.HasPrefix(typ, "aws_") {
			types[typ] = true
			if hasUnknown(change["after_unknown"]) {
				unknown[typ] = true
			}
			aws = append(aws, rc)
		} else {
			results = append(results, extraChecks(typ, after, change["after_unknown"])...)
		}
	}
	if len(aws) > 0 {
		e, err := load()
		if err != nil {
			return nil, err
		}
		for _, c := range e.controls {
			if !applies(c, types) {
				continue
			}
			item, err := e.evaluate(ctx, c, aws)
			if err != nil {
				return nil, err
			}
			if len(unknown) > 0 && applies(c, unknown) && item.Status == "pass" {
				item.Status = "review"
			}
			results = append(results, item)
		}
	}
	return results, nil
}

func Format(results []Result) string {
	var b strings.Builder
	count := map[string]int{}
	for _, r := range results {
		count[r.Status]++
		if r.Status == "pass" {
			continue
		}
		fmt.Fprintf(&b, "%-6s %-6s %-10s %s  %s\n", strings.ToUpper(r.Status), r.Cloud, r.ID, r.Severity, strings.Join(r.Criteria, ", "))
	}
	if len(results) == 0 {
		return "No applicable plan controls. This does not establish compliance."
	}
	return fmt.Sprintf("%d pass · %d fail · %d review (unknown or absent values)\n%s", count["pass"], count["fail"], count["review"], b.String())
}
