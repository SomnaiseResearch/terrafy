package tftools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// maxCallerRoots bounds how many root modules that call a changed module
// one check plans; the others are named.
const maxCallerRoots = 3

// checkCallers checks the root modules that use a changed module and that
// the check did not cover itself. A change to modules/vpc lands in every
// environment that calls it: each must still validate (a removed variable
// a caller passes, a new required one it does not, a removed output it
// reads), and a virtual plan against the start of the turn says what the
// change does to its objects there.
func (g *Gate) checkCallers(ctx context.Context, changed []string, emit func(agent.Event)) (string, bool) {
	if g.Review || g.E.Runner.Bin == nil || ctx.Err() != nil || !g.E.Cfg.Gate.Validate {
		return "", true
	}
	ws, err := terraform.Scan(g.E.Root)
	if err != nil {
		return "", true
	}
	covered := map[string]bool{}
	var dirs []string
	for _, d := range changed {
		abs, err := filepath.Abs(d)
		if err != nil {
			continue
		}
		covered[abs] = true
		dirs = append(dirs, abs)
	}
	var roots []string
	for _, r := range ws.AffectedRoots(dirs) {
		if !covered[r] {
			roots = append(roots, r)
		}
	}
	if len(roots) == 0 {
		return "", true
	}
	stage := func(status, detail string) {
		if emit != nil {
			emit(agent.Event{Kind: agent.EvGate, GateStage: "callers", GateStatus: status, Text: detail})
		}
	}
	var more []string
	if len(roots) > maxCallerRoots {
		for _, r := range roots[maxCallerRoots:] {
			more = append(more, g.Env.Rel(r))
		}
		roots = roots[:maxCallerRoots]
	}
	var b strings.Builder
	pass := true
	blocking := 0
	for _, root := range roots {
		if ctx.Err() != nil {
			break
		}
		rel := g.Env.Rel(root)
		stage("running", rel)
		var found []gateFinding
		var passed []string
		res, err := g.E.Runner.ValidateCopy(ctx, g.E.Root, root)
		switch {
		case err != nil && configInvalid(err.Error()):
			found = append(found, gateFinding{blocking: true, text: "validate: init rejected the configuration: " + initErrors(err.Error())})
		case err != nil:
			found = append(found, gateFinding{blocking: false, text: "validate could not run: " + oneLine(err.Error(), 200)})
		case !res.Valid:
			for _, d := range res.Diagnostics {
				if d.Severity != "error" {
					continue
				}
				loc := ""
				if d.Range != nil {
					name := d.Range.Filename
					if !filepath.IsAbs(name) {
						name = filepath.ToSlash(filepath.Join(rel, name))
					}
					loc = fmt.Sprintf("%s:%d: ", name, d.Range.Start.Line)
				}
				found = append(found, gateFinding{blocking: true, text: "validate: " + loc + d.Summary + ". " + oneLine(d.Detail, 300)})
			}
		default:
			passed = append(passed, "validate")
			// What the change does to the objects this root module has
			// deployed: against its local state, the real provider decides
			// which changes replace an object.
			if risks := g.destroyRisks(ctx, root); len(risks) > 0 {
				found = append(found, risks...)
			}
			if g.E.Cfg.Gate.MockPlan != "off" {
				if vp := g.virtualPlan(ctx, root); vp != nil {
					for _, e := range vp.Errors {
						if !strings.HasPrefix(e, "base version: ") {
							found = append(found, gateFinding{blocking: mockTypeErrorRE.MatchString(e), text: "plan (mocked providers): " + e})
						}
					}
					found = append(found, g.virtualFindings(root, vp)...)
					if !vp.Changes() {
						passed = append(passed, "no change to its objects")
					}
				}
			}
		}
		fmt.Fprintf(&b, "Root module %s, which uses a changed module:\n", rel)
		for _, f := range found {
			if f.blocking {
				b.WriteString("  MUST FIX: " + f.text + "\n")
				pass = false
				blocking++
			} else {
				b.WriteString("  note: " + f.text + "\n")
			}
		}
		if len(passed) > 0 {
			b.WriteString("  passed: " + strings.Join(passed, ", ") + "\n")
		}
	}
	if len(more) > 0 {
		fmt.Fprintf(&b, "Also uses a changed module, not checked here: %s. Validate them with tf_validate when the change matters there.\n", strings.Join(more, ", "))
	}
	if pass {
		stage("pass", fmt.Sprintf("%d root module(s)", len(roots)))
	} else {
		stage("fail", fmt.Sprintf("%d to fix in root modules that use the change", blocking))
	}
	return b.String(), pass
}

// checkStateReaders checks the root modules whose state other root
// modules read (terraform_remote_state, tfe_outputs): an output the
// change removes that a reader still uses blocks, since the reader's next
// plan fails; a reader that uses an output the change adds must be
// applied after it, which the agent should tell the user.
func (g *Gate) checkStateReaders(changed []string) (string, bool) {
	if g.Review {
		return "", true
	}
	ws, err := terraform.Scan(g.E.Root)
	if err != nil {
		return "", true
	}
	var tree map[string][]byte
	if g.Env != nil && g.Env.Checkpoints != nil {
		tree, _ = g.Env.Checkpoints.Tree()
	}
	var b strings.Builder
	pass := true
	for _, d := range changed {
		dir, err := filepath.Abs(d)
		if err != nil {
			continue
		}
		m := ws.Find(dir)
		if m == nil || !m.Root {
			continue
		}
		readers := ws.ReadersOf(dir)
		if len(readers) == 0 {
			continue
		}
		now := map[string]bool{}
		for _, o := range m.Outputs {
			now[o.Name] = true
		}
		before := outputsAt(tree, dir)
		rel := g.Env.Rel(dir)
		var lines []string
		for _, r := range readers {
			for _, o := range r.Outputs {
				switch {
				case !now[o] && before[o]:
					pass = false
					lines = append(lines, fmt.Sprintf("  MUST FIX: %s reads output %q of %s through %s; this change removes it, so the next plan of %s fails. Keep the output until no reader uses it, or change %s in the same change.",
						g.Env.Rel(r.Dir), o, rel, r.Address, g.Env.Rel(r.Dir), g.Env.Rel(r.Dir)))
				case now[o] && before != nil && !before[o]:
					lines = append(lines, fmt.Sprintf("  note: %s reads the new output %q of %s through %s: apply %s first, then %s, and tell the user the order.",
						g.Env.Rel(r.Dir), o, rel, r.Address, rel, g.Env.Rel(r.Dir)))
				}
			}
		}
		if len(lines) > 0 {
			fmt.Fprintf(&b, "Root modules that read the state of %s:\n%s\n", rel, strings.Join(lines, "\n"))
		}
	}
	return b.String(), pass
}

// outputsAt returns the outputs a module declared in the turn's snapshot,
// or nil without one.
func outputsAt(tree map[string][]byte, dir string) map[string]bool {
	if tree == nil {
		return nil
	}
	out := map[string]bool{}
	for path, data := range tree {
		if filepath.Dir(path) != filepath.Clean(dir) || !strings.HasSuffix(path, ".tf") {
			continue
		}
		f, diags := hclsyntax.ParseConfig(data, filepath.Base(path), hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		body, ok := f.Body.(*hclsyntax.Body)
		if !ok {
			continue
		}
		for _, blk := range body.Blocks {
			if blk.Type == "output" && len(blk.Labels) == 1 {
				out[blk.Labels[0]] = true
			}
		}
	}
	return out
}

// resourcesAtTurnStart names the resources (type.name) a module declared
// when the turn began, from the turn's snapshot; ok is false without one.
func (g *Gate) resourcesAtTurnStart(dir string) (map[string]bool, bool) {
	if g.Review || g.Env == nil || g.Env.Checkpoints == nil {
		return nil, false
	}
	tree, ok := g.Env.Checkpoints.Tree()
	if !ok {
		return nil, false
	}
	out := map[string]bool{}
	for path, data := range tree {
		if filepath.Dir(path) != filepath.Clean(dir) || !strings.HasSuffix(path, ".tf") {
			continue
		}
		f, diags := hclsyntax.ParseConfig(data, filepath.Base(path), hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		body, ok := f.Body.(*hclsyntax.Body)
		if !ok {
			continue
		}
		for _, blk := range body.Blocks {
			if blk.Type == "resource" && len(blk.Labels) == 2 {
				out[blk.Labels[0]+"."+blk.Labels[1]] = true
			}
		}
	}
	return out, true
}
