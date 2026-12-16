package terraform

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// EvalResult is the value of one expression in a module's context.
type EvalResult struct {
	Expr string
	// Value is the value as JSON when it is known at plan time.
	Value json.RawMessage
	// Unknown is "all" when the value is known only after apply (it
	// depends on what a resource returns), "part" when some of it is.
	Unknown string
	Error   string
}

const (
	evalTestFile   = "zz_terrafy_eval.tftest.hcl"
	evalOutputFile = "zz_terrafy_eval.tf"
	evalOutput     = "terrafy_eval_"
)

// Evaluate computes expressions in the context of a module offline: each
// becomes an output of a copy of the project, which is planned with every
// provider mocked. Values that depend only on variables, locals, data
// sources (mocked) and functions are known; values that need what a
// resource returns are known only after apply. vars are HCL values for
// variables; other required variables get placeholders.
func Evaluate(ctx context.Context, r *Runner, projectRoot, moduleDir string, m *Module, exprs []string, vars map[string]string) ([]EvalResult, error) {
	results := make([]EvalResult, len(exprs))
	var valid []int
	for i, e := range exprs {
		results[i].Expr = e
		if _, diags := hclsyntax.ParseExpression([]byte(e), "expression", hcl.InitialPos); diags.HasErrors() {
			results[i].Error = "not an expression: " + diags.Error()
			continue
		}
		valid = append(valid, i)
	}
	if len(valid) == 0 {
		return results, nil
	}
	if m.Imports > 0 {
		return nil, fmt.Errorf("the module has import blocks, which a mocked plan cannot run")
	}
	mw, skipped := prepareMock(ctx, r, projectRoot, moduleDir, m)
	if mw == nil {
		return nil, fmt.Errorf("%s", skipped)
	}
	defer os.RemoveAll(mw.work)
	test, err := mockTest(m, vars, mw.extra...)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(mw.dir, evalTestFile), []byte(strings.Replace(test, `run "terrafy_mock_plan"`, `run "terrafy_eval"`, 1)), 0o644); err != nil {
		return nil, err
	}
	// An expression that fails stops the plan for all; run again without
	// the ones that failed, at most once per expression.
	for len(valid) > 0 {
		var src strings.Builder
		lineOf := map[int]int{} // first line of each output block -> expression
		line := 1
		for _, i := range valid {
			lineOf[line] = i
			// Sensitive, so an expression over a sensitive value plans;
			// the plan's JSON still carries the value.
			fmt.Fprintf(&src, "output %q {\n  value     = %s\n  sensitive = true\n}\n\n", fmt.Sprint(evalOutput, i), exprs[i])
			line += 5
		}
		if err := os.WriteFile(filepath.Join(mw.dir, evalOutputFile), []byte(src.String()), 0o644); err != nil {
			return nil, err
		}
		out, err := r.Run(ctx, mw.dir, []string{"test", "-json", "-verbose", "-no-color", "-filter=" + evalTestFile}, RunOptions{})
		if err != nil && out == nil {
			return nil, err
		}
		plan, diags := evalOutcome(out.Stdout)
		if plan != nil {
			for _, i := range valid {
				name := fmt.Sprint(evalOutput, i)
				if o, ok := plan.Outputs[name]; ok {
					results[i].Value = o.Value
				}
				results[i].Unknown = unknownOf(plan.Unknown[name])
			}
			return results, nil
		}
		// Map the errors to the expressions whose block they point at.
		failed := map[int]bool{}
		var general []string
		for _, d := range diags {
			if d.file == evalOutputFile {
				start := 1
				for l := range lineOf {
					if l <= d.line && l > start {
						start = l
					}
				}
				if i, ok := lineOf[start]; ok {
					failed[i] = true
					if results[i].Error == "" {
						results[i].Error = d.text
					}
					continue
				}
			}
			general = append(general, d.text)
		}
		if len(failed) == 0 {
			if len(general) == 0 {
				general = []string{oneLineOf(lastLinesOf(out.Combined(), 4), 300)}
			}
			return nil, fmt.Errorf("the module does not plan with mocked providers: %s", strings.Join(general, "; "))
		}
		var rest []int
		for _, i := range valid {
			if !failed[i] {
				rest = append(rest, i)
			}
		}
		valid = rest
	}
	return results, nil
}

type evalPlan struct {
	Outputs map[string]struct {
		Value json.RawMessage `json:"value"`
	}
	Unknown map[string]json.RawMessage
}

type evalDiag struct {
	file string
	line int
	text string
}

// evalOutcome reads the plan of the run, or the errors that stopped it,
// from the JSON lines of terraform test.
func evalOutcome(stdout string) (*evalPlan, []evalDiag) {
	var plan *evalPlan
	var diags []evalDiag
	sc := bufio.NewScanner(strings.NewReader(stdout))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var msg struct {
			Type string `json:"type"`
			Plan *struct {
				PlannedValues struct {
					Outputs map[string]struct {
						Value json.RawMessage `json:"value"`
					} `json:"outputs"`
				} `json:"planned_values"`
				OutputChanges map[string]struct {
					After        json.RawMessage `json:"after"`
					AfterUnknown json.RawMessage `json:"after_unknown"`
				} `json:"output_changes"`
			} `json:"test_plan"`
			Diagnostic *struct {
				Severity string `json:"severity"`
				Summary  string `json:"summary"`
				Detail   string `json:"detail"`
				Range    *struct {
					Filename string `json:"filename"`
					Start    struct {
						Line int `json:"line"`
					} `json:"start"`
				} `json:"range"`
			} `json:"diagnostic"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		if msg.Plan != nil {
			// terraform test leaves planned_values.outputs empty; the output
			// changes carry the values, sensitive ones too.
			p := &evalPlan{Outputs: msg.Plan.PlannedValues.Outputs, Unknown: map[string]json.RawMessage{}}
			if p.Outputs == nil {
				p.Outputs = map[string]struct {
					Value json.RawMessage `json:"value"`
				}{}
			}
			for name, c := range msg.Plan.OutputChanges {
				p.Unknown[name] = c.AfterUnknown
				if _, ok := p.Outputs[name]; !ok || len(p.Outputs[name].Value) == 0 {
					p.Outputs[name] = struct {
						Value json.RawMessage `json:"value"`
					}{c.After}
				}
			}
			plan = p
		}
		if d := msg.Diagnostic; d != nil && d.Severity == "error" {
			e := evalDiag{text: strings.TrimSuffix(d.Summary, ".")}
			if d.Detail != "" {
				e.text += ": " + oneLineOf(d.Detail, 300)
			}
			if d.Range != nil {
				e.file, e.line = filepath.Base(d.Range.Filename), d.Range.Start.Line
			}
			diags = append(diags, e)
		}
	}
	if plan != nil && len(diags) > 0 {
		return nil, diags
	}
	return plan, diags
}

// unknownOf reads an output's after_unknown: true is wholly unknown, an
// object or list with any true inside is partly unknown.
func unknownOf(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	switch {
	case s == "" || s == "false" || s == "null":
		return ""
	case s == "true":
		return "all"
	case strings.Contains(s, "true"):
		return "part"
	}
	return ""
}

// HCLValues turns JSON values into HCL literals for variables.
func HCLValues(vars map[string]any) map[string]string {
	if len(vars) == 0 {
		return nil
	}
	out := map[string]string{}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = hclLiteral(vars[k])
	}
	return out
}
