package split

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// Proof is what checking a split found.
type Proof struct {
	// Valid says whether both root modules validate.
	Valid  bool     `json:"valid"`
	Errors []string `json:"errors,omitempty"`
	// Planned is true when both states were planned offline.
	Planned bool `json:"planned"`
	// Changes are what either plan would change; a split that is right
	// changes nothing.
	Changes []string `json:"changes,omitempty"`
	// Skipped says why the plans did not run.
	Skipped string `json:"skipped,omitempty"`
}

// Prove checks a split in a scratch copy of the project: both root modules
// validate, and with a state, the state split in two plans with no change
// on either side, each planned offline against its half (AWS and helper
// providers; nothing reaches a cloud). The other side's outputs are read
// from the plan of the side that writes them.
func Prove(ctx context.Context, r *terraform.Runner, projectRoot string, p *Plan) (*Proof, error) {
	proof := &Proof{}
	work, err := os.MkdirTemp("", "terrafy-split-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	if err := terraform.CopyProject(projectRoot, work); err != nil {
		return nil, err
	}
	mapPath := func(path string) (string, error) {
		rel, err := filepath.Rel(projectRoot, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			return "", fmt.Errorf("%s is outside the project %s", path, projectRoot)
		}
		return filepath.Join(work, rel), nil
	}
	oldDir, err := mapPath(p.Dir)
	if err != nil {
		return nil, err
	}
	newDir, err := mapPath(p.To)
	if err != nil {
		return nil, err
	}
	for path, data := range p.Files {
		target, err := mapPath(path)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		_ = os.Remove(target) // a link to the original
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return nil, err
		}
	}
	proof.Valid = true
	for _, dir := range []string{oldDir, newDir} {
		v, err := r.ValidateCopy(ctx, work, dir)
		rel, _ := filepath.Rel(work, dir)
		switch {
		case err != nil:
			proof.Valid = false
			proof.Errors = append(proof.Errors, rel+": "+errorLines(err.Error()))
		case !v.Valid:
			proof.Valid = false
			proof.Errors = append(proof.Errors, rel+": "+strings.TrimSpace(terraform.FormatDiagnostics(dir, v.Diagnostics)))
		}
	}
	if !proof.Valid {
		return proof, nil
	}
	if p.StateFile == "" {
		proof.Skipped = "no state, so the plans could not run"
		return proof, nil
	}
	// A module that reads other states could only be planned by reading
	// them, from a real backend with real credentials: the proof stops.
	own := map[string]bool{stateName(p.To): true, stateName(p.Dir): true}
	for _, dir := range []string{oldDir, newDir} {
		if reads := otherStateReads(dir, own); len(reads) > 0 {
			proof.Skipped = "the module reads other states (" + strings.Join(reads, ", ") + "), which an offline plan cannot read"
			return proof, nil
		}
	}
	moved := map[string]bool{}
	for _, a := range p.Moved {
		moved[a] = true
	}
	if err := splitStates(p.StateFile, moved, p.MovedOutputs, filepath.Join(oldDir, "terraform.tfstate"), filepath.Join(newDir, "terraform.tfstate")); err != nil {
		proof.Skipped = "the state could not be split: " + err.Error()
		return proof, nil
	}
	// The halves already hold the objects: no imports, and plans against
	// local copies, not the backend.
	_ = os.Remove(filepath.Join(newDir, "imports.tf"))
	for _, dir := range []string{oldDir, newDir} {
		if err := dropBackends(dir); err != nil {
			return nil, err
		}
	}
	// The side whose outputs the other reads goes first.
	first, second := newDir, oldDir
	firstName := stateName(p.To)
	for _, l := range p.Links {
		if !l.ToNew {
			first, second, firstName = oldDir, newDir, stateName(p.Dir)
			break
		}
	}
	plan := func(dir string) (*terraform.PlanResult, error) {
		m, err := terraform.ScanModule(dir)
		if err != nil {
			return nil, err
		}
		out, err := os.MkdirTemp("", "terrafy-split-plan-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(out)
		return r.OfflineStatePlan(ctx, work, dir, out, m, terraform.PlanOptions{})
	}
	res, err := plan(first)
	if err != nil {
		proof.Skipped = "offline plans need the AWS provider and a state copy: " + firstLine(err.Error())
		return proof, nil
	}
	proof.Changes = append(proof.Changes, changesOf(work, first, res)...)
	values := map[string]any{}
	if res.Plan != nil && res.Plan.PlannedValues != nil {
		for name, o := range res.Plan.PlannedValues.Outputs {
			if o != nil {
				values[name] = o.Value
			}
		}
	}
	if len(p.Links) > 0 {
		if err := readLocally(second, firstName, values); err != nil {
			return nil, err
		}
	}
	res, err = plan(second)
	if err != nil {
		proof.Skipped = "offline plans need the AWS provider and a state copy: " + firstLine(err.Error())
		return proof, nil
	}
	proof.Changes = append(proof.Changes, changesOf(work, second, res)...)
	proof.Planned = true
	return proof, nil
}

// otherStateReads lists the terraform_remote_state data sources of a
// module that are not the split's own.
func otherStateReads(dir string, own map[string]bool) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "*.tf"))
	var out []string
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		f, diags := hclwrite.ParseConfig(src, filepath.Base(path), hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		for _, b := range f.Body().Blocks() {
			if b.Type() == "data" && len(b.Labels()) == 2 && b.Labels()[0] == "terraform_remote_state" && !own[b.Labels()[1]] {
				out = append(out, "data.terraform_remote_state."+b.Labels()[1])
			}
		}
	}
	sort.Strings(out)
	return out
}

// changesOf lists what a plan changes, named by module.
func changesOf(work, dir string, res *terraform.PlanResult) []string {
	rel, _ := filepath.Rel(work, dir)
	var out []string
	for _, c := range res.Analysis.Changes {
		if c.Action != "no-op" && c.Action != "read" {
			out = append(out, fmt.Sprintf("%s: %s %s", filepath.ToSlash(rel), c.Action, c.Address))
		}
	}
	return out
}

// dropBackends removes backend blocks from a module's files.
func dropBackends(dir string) error {
	files, _ := filepath.Glob(filepath.Join(dir, "*.tf"))
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, diags := hclwrite.ParseConfig(src, filepath.Base(path), hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		changed := false
		for _, b := range f.Body().Blocks() {
			if b.Type() != "terraform" {
				continue
			}
			for _, inner := range b.Body().Blocks() {
				if inner.Type() == "backend" {
					b.Body().RemoveBlock(inner)
					changed = true
				}
			}
		}
		if changed {
			_ = os.Remove(path)
			if err := os.WriteFile(path, f.Bytes(), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

// readLocally points the terraform_remote_state data source of a module at
// an empty local state whose defaults are the other side's planned
// outputs, so the module plans without reaching a backend.
func readLocally(dir, name string, values map[string]any) error {
	empty := filepath.Join(dir, "zz-terrafy-empty.tfstate")
	if err := os.WriteFile(empty, []byte(`{"version":4,"terraform_version":"1.0.0","serial":1,"lineage":"terrafy-split","outputs":{},"resources":[],"check_results":null}`), 0o600); err != nil {
		return err
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var defaults strings.Builder
	defaults.WriteString("{\n")
	for _, k := range keys {
		fmt.Fprintf(&defaults, "    %s = %s\n", k, literal(values[k]))
	}
	defaults.WriteString("  }")
	files, _ := filepath.Glob(filepath.Join(dir, "*.tf"))
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, diags := hclwrite.ParseConfig(src, filepath.Base(path), hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		changed := false
		for _, b := range f.Body().Blocks() {
			if b.Type() == "data" && len(b.Labels()) == 2 && b.Labels()[0] == "terraform_remote_state" && b.Labels()[1] == name {
				body := b.Body()
				body.SetAttributeRaw("backend", hclwrite.TokensForValue(ctyString("local")))
				body.SetAttributeRaw("config", exprTokens("{ path = "+quote(filepath.ToSlash(empty))+" }"))
				body.SetAttributeRaw("defaults", exprTokens(defaults.String()))
				changed = true
			}
		}
		if changed {
			_ = os.Remove(path)
			if err := os.WriteFile(path, f.Bytes(), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func ctyString(s string) cty.Value { return cty.StringVal(s) }

// exprTokens returns the tokens of an HCL expression.
func exprTokens(expr string) hclwrite.Tokens {
	f, diags := hclwrite.ParseConfig([]byte("x = "+expr+"\n"), "expr.hcl", hcl.InitialPos)
	if diags.HasErrors() {
		return hclwrite.TokensForValue(cty.NullVal(cty.DynamicPseudoType))
	}
	return f.Body().GetAttribute("x").Expr().BuildTokens(nil)
}

// errorLines keeps the Error lines of Terraform's output, or the text.
func errorLines(s string) string {
	var out []string
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		l = strings.TrimSpace(strings.TrimLeft(l, "│╷╵ "))
		if strings.HasPrefix(l, "Error: ") && !strings.Contains(l, "problems during initialisation") {
			msg := l
			for _, next := range lines[i+1 : min(len(lines), i+6)] {
				if t := strings.TrimSpace(strings.TrimLeft(next, "│╷╵ ")); strings.HasPrefix(t, "on ") {
					msg += " (" + strings.TrimSuffix(t, ":") + ")"
					break
				}
			}
			out = append(out, msg)
		}
	}
	if len(out) == 0 {
		return firstLine(s)
	}
	return strings.Join(out, "; ")
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return s
}
