package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/gitrev"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tftools"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// affectedRoots returns the root modules a branch changes: the changed
// modules that are roots, and the roots that call a changed module,
// directly or through other modules of the repository.
func affectedRoots(ws *terraform.Workspace, dirs []string, deleted map[string][]string) []string {
	seen := map[string]bool{}
	var out []string
	var visit func(dir string)
	visit = func(dir string) {
		if seen[dir] {
			return
		}
		seen[dir] = true
		m := ws.Find(dir)
		if m == nil {
			return
		}
		if m.Root && len(m.Resources)+len(m.ModuleCalls)+len(m.DataSources) > 0 {
			out = append(out, dir)
		}
		for _, c := range ws.CallersOf(dir) {
			visit(c.Module.Dir)
		}
	}
	for _, d := range dirs {
		if _, gone := deleted[d]; !gone {
			visit(d)
		}
	}
	sort.Strings(out)
	return out
}

// rootSections writes, for each root module the branch changes, what it
// does to each object (a virtual plan, for at most max roots) and what
// other root modules read from its state. broken is true when the branch
// removes an output another root module reads.
func rootSections(ctx context.Context, e *tftools.Engine, env *tools.Env, top, mergeBase string, roots []string, max int, progress io.Writer) (string, bool) {
	if len(roots) == 0 {
		return "", false
	}
	baseRoot, err := os.MkdirTemp("", "terrafy-base-")
	if err != nil {
		return "", false
	}
	defer os.RemoveAll(baseRoot)
	if err := gitrev.Extract(ctx, top, mergeBase, baseRoot); err != nil {
		return fmt.Sprintf("Virtual plans and state readers skipped: the base version could not be read (%v).\n\n", err), false
	}
	ws := e.Workspace()
	var b strings.Builder
	broken := false
	planned, skipped := 0, 0
	for _, dir := range roots {
		rel := env.Rel(dir)
		var vp *terraform.VirtualPlan
		var plan string
		switch {
		case max <= 0:
		case planned >= max:
			skipped++
		case e.Runner == nil || e.Runner.Bin == nil:
			plan = "Virtual plan skipped: terraform was not found.\n\n"
		default:
			planned++
			fmt.Fprintf(progress, "Virtual plan of %s...\n", rel)
			v, err := e.Runner.VirtualPlan(ctx, terraform.VirtualPlanOptions{HeadRoot: top, BaseRoot: baseRoot, Module: mustRel(top, dir)})
			if err != nil {
				plan = fmt.Sprintf("Virtual plan skipped: %s\n\n", err)
			} else {
				vp, plan = v, v.Markdown()
			}
		}
		readers, bad := readersSection(env, ws, dir, filepath.Join(baseRoot, mustRel(top, dir)), vp)
		broken = broken || bad
		if plan == "" && readers == "" {
			continue
		}
		fmt.Fprintf(&b, "### 🔎 What the branch does to `%s`\n\n", rel)
		b.WriteString(plan)
		b.WriteString(readers)
	}
	if skipped > 0 {
		fmt.Fprintf(&b, "%d more root module(s) were not planned virtually (--virtual-plans %d).\n\n", skipped, max)
	}
	return b.String(), broken
}

// readersSection lists the root modules that read this one's state and
// what the branch does to the outputs they read: a removed output breaks
// their next plan, a changed value changes what they configure.
func readersSection(env *tools.Env, ws *terraform.Workspace, dir, baseDir string, vp *terraform.VirtualPlan) (string, bool) {
	readers := ws.ReadersOf(dir)
	if len(readers) == 0 {
		return "", false
	}
	after := map[string]bool{}
	if m := ws.Find(dir); m != nil {
		for _, o := range m.Outputs {
			after[o.Name] = true
		}
	}
	before := map[string]bool{}
	if m, err := terraform.ScanModule(baseDir); err == nil {
		for _, o := range m.Outputs {
			before[o.Name] = true
		}
	}
	changed := map[string]terraform.OutputChange{}
	if vp != nil {
		for _, o := range vp.Outputs {
			changed[o.Name] = o
		}
	}
	var b strings.Builder
	var problems []string
	broken, changes := false, false
	b.WriteString("**Read by other root modules**\n\n")
	for _, r := range readers {
		outs := make([]string, len(r.Outputs))
		for i, o := range r.Outputs {
			outs[i] = "`" + o + "`"
			switch {
			case before[o] && !after[o]:
				broken = true
				problems = append(problems, fmt.Sprintf("❌ `%s` reads output `%s` through `%s`; the branch removes it, so its next plan fails", env.Rel(r.Dir), o, r.Address))
			case changed[o].Action == "update":
				c := changed[o]
				changes = true
				problems = append(problems, fmt.Sprintf("⚠️ `%s` reads output `%s` through `%s`; its value changes (`%s` → `%s`)", env.Rel(r.Dir), o, r.Address, c.Before, c.After))
			}
		}
		line := fmt.Sprintf("- `%s` through `%s`", env.Rel(r.Dir), r.Address)
		if len(outs) > 0 {
			line += ": " + strings.Join(outs, ", ")
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n")
	for _, p := range problems {
		b.WriteString("- " + p + "\n")
	}
	switch {
	case broken:
		b.WriteString("\nKeep a removed output until no reader uses it, or change the readers in the same rollout.\n")
	case changes:
		b.WriteString("\nThe readers see the new values once this module is applied: plan them again then.\n")
	}
	b.WriteString("\n")
	return b.String(), broken
}
