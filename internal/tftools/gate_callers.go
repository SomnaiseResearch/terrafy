package tftools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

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
			found = append(found, gateFinding{true, "validate: init rejected the configuration: " + initErrors(err.Error())})
		case err != nil:
			found = append(found, gateFinding{false, "validate could not run: " + oneLine(err.Error(), 200)})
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
				found = append(found, gateFinding{true, "validate: " + loc + d.Summary + ". " + oneLine(d.Detail, 300)})
			}
		default:
			passed = append(passed, "validate")
			if g.E.Cfg.Gate.MockPlan != "off" {
				if vp := g.virtualPlan(ctx, root); vp != nil {
					for _, e := range vp.Errors {
						if !strings.HasPrefix(e, "base version: ") {
							found = append(found, gateFinding{mockTypeErrorRE.MatchString(e), "plan (mocked providers): " + e})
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
