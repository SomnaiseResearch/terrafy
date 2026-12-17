package tftools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/hcl/v2/hclwrite"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/cicheck"
	"github.com/SomnaiseResearch/terrafy/internal/scan"
	"github.com/SomnaiseResearch/terrafy/internal/secrets"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// PostWrite formats a written Terraform file and checks it: syntax, the
// provider schema (when loaded) and hardcoded secrets. The notes go back
// to the model in the tool result.
func (e *Engine) PostWrite(ctx context.Context, abs string) string {
	if isWorkflowFile(abs) {
		return workflowNotes(abs)
	}
	if !isTerraformFile(abs) {
		return ""
	}
	e.Invalidate()
	src, err := os.ReadFile(abs)
	if err != nil {
		return ""
	}
	var notes []string
	if e.Cfg.Terraform.AutoFormat && !strings.HasSuffix(abs, ".tfvars") {
		formatted := hclwrite.Format(src)
		if !bytes.Equal(formatted, src) {
			if _, diags := hclwrite.ParseConfig(src, abs, hclStart); !diags.HasErrors() {
				if os.WriteFile(abs, formatted, 0o644) == nil {
					src = formatted
					notes = append(notes, "Formatted to terraform fmt style.")
				}
			}
		}
	}
	if strings.HasSuffix(abs, ".tf") {
		m, err := terraform.ScanModule(filepath.Dir(abs))
		if err == nil {
			loaded := e.SchemasFor(ctx, m)
			issues := terraform.CheckFile(abs, src, m, loaded)
			issues = append(issues, terraform.SecretsInState(abs, src, m, loaded)...)
			if len(issues) > 0 {
				var lines []string
				for _, i := range issues {
					lines = append(lines, fmt.Sprintf("  line %d: %s: %s", i.Line, i.Severity, i.Message))
				}
				label := "Check"
				if len(loaded) > 0 {
					var ps []string
					for _, l := range loaded {
						ps = append(ps, strings.TrimPrefix(l.Address, "registry.terraform.io/")+" "+l.Version)
					}
					sort.Strings(ps)
					label = "Schema check against " + strings.Join(ps, ", ")
				}
				notes = append(notes, label+" found problems in "+filepath.Base(abs)+":\n"+strings.Join(lines, "\n"))
			} else if len(loaded) > 0 {
				notes = append(notes, "Schema check passed.")
			} else if len(m.Resources)+len(m.DataSources) > 0 {
				notes = append(notes, "Schema check skipped: no provider schema is loaded for this module yet (tf_schema loads it).")
			}
		}
	}
	for _, f := range secrets.Scan(string(src)) {
		notes = append(notes, fmt.Sprintf("Possible hardcoded secret (%s) at line %d. Use a sensitive variable, an ephemeral value or a secret manager instead.", f.Name, f.Line))
	}
	return strings.Join(notes, "\n")
}

var hclStart = hclStartPos()

// Gate is the quality gate that runs before the agent finishes a turn.
type Gate struct {
	E   *Engine
	Env *tools.Env
	// BaseRef is the git revision that shows what exists before the
	// change, for the destroy check (default HEAD; reviews use the merge
	// base of the pull request).
	BaseRef string
	// Review marks a gate whose report people read (terrafy review):
	// destroy risks are warnings there, not blocking.
	Review bool

	mu        sync.Mutex
	prev      map[string]map[string]bool // module dir -> scanner finding keys of the last check
	prevFiles map[string]map[string]bool // module dir -> files the last check covered (nil: all)
	deployed  map[string]deployOutcome   // module dir + content hash -> deploy stage result
	riskSeen  map[string]bool            // module dir + address -> destroy risk reported before
	prices    map[string]priced          // plan or module content hash -> Infracost estimate
}

// virtualPlan plans the module against the project as the turn found it
// (the turn's snapshot of the Terraform files), or returns nil when that
// is not possible: no snapshot, a module new in this turn, a review,
// Terraform before 1.11, or a base that does not plan with mocks. The
// mocked plan of the module alone runs then.
func (g *Gate) virtualPlan(ctx context.Context, dir string) *terraform.VirtualPlan {
	vp, _ := g.virtualPlanWhy(ctx, dir)
	return vp
}

// virtualPlanWhy is virtualPlan, and when a virtual plan was possible but
// the module as the turn found it did not plan, why: then no replacement
// of an existing object was checked, which the agent must know.
func (g *Gate) virtualPlanWhy(ctx context.Context, dir string) (*terraform.VirtualPlan, string) {
	if g.Review || g.Env == nil || g.Env.Checkpoints == nil || g.E.Runner.Bin == nil || g.E.Runner.Bin.IsTofu() {
		return nil, ""
	}
	tree, ok := g.Env.Checkpoints.Tree()
	if !ok {
		return nil, ""
	}
	existed := false
	for path := range tree {
		if filepath.Dir(path) == filepath.Clean(dir) && strings.HasSuffix(path, ".tf") {
			existed = true
			break
		}
	}
	rel, err := filepath.Rel(g.E.Root, dir)
	if !existed || err != nil || strings.HasPrefix(rel, "..") {
		return nil, ""
	}
	baseRoot, err := os.MkdirTemp("", "terrafy-gate-base-")
	if err != nil {
		return nil, ""
	}
	defer os.RemoveAll(baseRoot)
	if copyProject(g.E.Root, baseRoot) != nil || restoreTree(baseRoot, g.E.Root, tree) != nil {
		return nil, ""
	}
	vp, err := g.E.Runner.VirtualPlan(ctx, terraform.VirtualPlanOptions{HeadRoot: g.E.Root, BaseRoot: baseRoot, Module: rel})
	if err != nil {
		return nil, whyNoVirtualPlan(err.Error())
	}
	if vp.Plan == nil {
		var base []string
		for _, e := range vp.Errors {
			if !strings.HasPrefix(e, "base version: ") {
				return vp, "" // the change itself does not plan: report that
			}
			base = append(base, strings.TrimPrefix(e, "base version: "))
		}
		// The module as the turn found it did not plan with mocks.
		return nil, whyNoVirtualPlan(strings.Join(base, "; "))
	}
	return vp, ""
}

// virtualFindings turns a virtual plan into what the agent must hear:
// replacements the real provider forces and destroys of objects whose
// prevent_destroy went with their block block once; a summary of what
// the change does to existing objects is a note, so the agent can check
// it against what was asked.
func (g *Gate) virtualFindings(dir string, vp *terraform.VirtualPlan) []gateFinding {
	var out []gateFinding
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.riskSeen == nil {
		g.riskSeen = map[string]bool{}
	}
	once := func(addr, text string) {
		key := dir + "\x00virtual\x00" + addr
		if g.riskSeen[key] {
			out = append(out, gateFinding{blocking: false, text: text + " Kept after the warning, so it is treated as intended: say so in your answer."})
			return
		}
		g.riskSeen[key] = true
		out = append(out, gateFinding{blocking: true, text: text + " If that is intended (the user asked for it), keep the change and say so in your answer."})
	}
	var changed []string
	for _, o := range vp.Objects {
		switch {
		case o.Action == "replace":
			text := "replace: the change replaces " + o.Address
			if why := firstNote(o.Notes); strings.HasPrefix(why, "the provider replaces it: ") {
				text += " (" + strings.TrimPrefix(why, "the provider replaces it: ") + ")"
			}
			text += "."
			if o.Risk == "critical" {
				text += " It holds data, which a replacement loses."
			}
			once(o.Address, text)
		case o.Action == "delete" && strings.Contains(firstNote(o.Notes), "prevent_destroy"):
			once(o.Address, "destroy: "+o.Address+" had prevent_destroy = true when the turn began; with its block removed, nothing stops its destroy.")
		}
		if o.Action == "update" || o.Action == "replace" {
			var paths []string
			for i, a := range o.Attributes {
				if i == 4 {
					paths = append(paths, "...")
					break
				}
				paths = append(paths, a.Path)
			}
			changed = append(changed, fmt.Sprintf("%s %s (%s)", o.Action, o.Address, strings.Join(paths, ", ")))
		}
	}
	// Outputs of a root module are an interface: other states, CI jobs and
	// scripts read them.
	var gone []string
	for _, o := range vp.Outputs {
		if o.Action == "delete" && !strings.HasPrefix(o.Name, "terrafy_") {
			gone = append(gone, o.Name)
		}
	}
	if len(gone) > 0 {
		out = append(out, gateFinding{blocking: false, text: "the change removes the output(s) " + strings.Join(gone, ", ") +
			" of this root module: whatever reads them (other root modules' remote state, CI jobs, scripts) loses them. Say so in your answer, or keep them if the user did not ask to remove them."})
	}
	if len(changed) > 0 {
		if len(changed) > 8 {
			changed = append(changed[:8:8], fmt.Sprintf("and %d more", len(changed)-8))
		}
		out = append(out, gateFinding{blocking: false, text: "what the change does to existing objects (virtual plan against the start of this turn: " + vp.Counts() + "): " +
			strings.Join(changed, "; ") + ". Check that this is what was asked."})
	}
	return out
}

// moveFrom is the from address of a moved block suggestion.
func moveFrom(hint string) string {
	f := strings.Fields(hint)
	for i := 0; i+2 < len(f); i++ {
		if f[i] == "from" && f[i+1] == "=" {
			return f[i+2]
		}
	}
	return ""
}

func firstNote(notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return notes[0]
}

// compareRound records this round's scanner findings for dir and returns
// which of them are new since the previous check of the same files, and
// how many earlier findings are gone. Fixes that trade one finding for
// another are a known failure mode of repair loops.
func (g *Gate) compareRound(dir string, keys map[string]string, files []string) (isNew map[string]bool, resolved int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.prev == nil {
		g.prev = map[string]map[string]bool{}
		g.prevFiles = map[string]map[string]bool{}
	}
	prev, had := g.prev[dir]
	prevFiles := g.prevFiles[dir]
	covered := func(file string) bool { return prevFiles == nil || prevFiles[file] }
	isNew = map[string]bool{}
	cur := map[string]bool{}
	for k, file := range keys {
		cur[k] = true
		if had && !prev[k] && covered(file) {
			isNew[k] = true
		}
	}
	if had {
		for k := range prev {
			if !cur[k] {
				resolved++
			}
		}
	}
	g.prev[dir] = cur
	if len(files) == 0 {
		g.prevFiles[dir] = nil
	} else {
		fs := map[string]bool{}
		for _, f := range files {
			fs[f] = true
		}
		g.prevFiles[dir] = fs
	}
	return isNew, resolved
}

// whyNoVirtualPlan says in a few words why the turn's start did not plan.
func whyNoVirtualPlan(err string) string {
	switch {
	case strings.Contains(err, "does not match configured version constraint"), strings.Contains(err, "no available releases match"):
		return "the change moves a provider to a version the code at the turn's start does not allow"
	case strings.Contains(err, "Module not installed"), strings.Contains(err, "module source"):
		return "a module of the turn's start could not be installed"
	}
	return "the module as the turn found it did not plan: " + oneLine(err, 160)
}

// findingIDs names a finding by each tool's rule id with its resource, so
// a finding matches its earlier self even when the merge picked another
// tool to lead it.
func findingIDs(f scan.Finding) []string {
	where := f.Resource
	if where == "" {
		where = filepath.Base(f.File)
	}
	ids := []string{f.Tool + ":" + f.RuleID + "|" + where}
	for _, a := range f.Also {
		ids = append(ids, a+"|"+where)
	}
	return ids
}

func hadFinding(before map[string]bool, f scan.Finding) bool {
	for _, id := range findingIDs(f) {
		if before[id] {
			return true
		}
	}
	return false
}

// turnStartFindings scans the module as the turn found it and returns the
// ids of its findings (findingIDs), or nil when there is no record of the
// turn's start or the module is new in this turn.
func (g *Gate) turnStartFindings(ctx context.Context, dir string, opts scan.Options) map[string]bool {
	if g.Review || g.Env == nil || g.Env.Checkpoints == nil {
		return nil
	}
	tree, ok := g.Env.Checkpoints.Tree()
	if !ok {
		return nil
	}
	existed := false
	for path := range tree {
		if filepath.Dir(path) == filepath.Clean(dir) && strings.HasSuffix(path, ".tf") {
			existed = true
			break
		}
	}
	rel, err := filepath.Rel(g.E.Root, dir)
	if !existed || err != nil || strings.HasPrefix(rel, "..") {
		return nil
	}
	baseRoot, err := os.MkdirTemp("", "terrafy-gate-base-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(baseRoot)
	if copyProject(g.E.Root, baseRoot) != nil || restoreTree(baseRoot, g.E.Root, tree) != nil {
		return nil
	}
	rep := g.E.Scan(ctx, filepath.Join(baseRoot, rel), opts)
	out := map[string]bool{}
	for _, f := range rep.Findings {
		for _, id := range findingIDs(f) {
			out[id] = true
		}
	}
	return out
}

type gateFinding struct {
	blocking bool
	text     string
	// relay marks a note the user must hear even when the gate passes:
	// the agent gets one more step to pass it on.
	relay bool
}

var suppressionRE = regexp.MustCompile(`(?i)(checkov:skip=[^\s]+|trivy:ignore:[^\s]+|tfsec:ignore:[^\s]+|terrafy:ignore:[^\s]+|tflint-ignore:\s*[^\s]+|kics-scan\s+(?:ignore-line|ignore-block|disable=[^\s]+))(.*)$`)

// Check implements agent.Gate.
func (g *Gate) Check(ctx context.Context, changed []string, emit func(agent.Event)) (string, bool) {
	byDir := map[string][]string{}
	var terragrunt []string
	for _, f := range changed {
		if _, err := os.Stat(f); err != nil {
			continue // deleted
		}
		if filepath.Base(f) == "terragrunt.hcl" || strings.HasSuffix(f, ".terragrunt.hcl") {
			terragrunt = append(terragrunt, f)
			continue
		}
		if !strings.HasSuffix(f, ".tf") {
			continue
		}
		byDir[filepath.Dir(f)] = append(byDir[filepath.Dir(f)], f)
	}
	// Terragrunt files are not Terraform modules: check their syntax.
	var tgReport string
	tgPass := true
	if len(terragrunt) > 0 {
		var b strings.Builder
		for _, f := range terragruntSyntax(terragrunt) {
			tgPass = false
			b.WriteString("  MUST FIX: " + f.text + "\n")
		}
		if b.Len() > 0 {
			tgReport = "Terragrunt configuration:\n" + b.String()
		}
	}
	if len(byDir) == 0 {
		return tgReport, tgPass
	}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	var report strings.Builder
	report.WriteString(tgReport)
	pass := tgPass
	for _, dir := range dirs {
		text, ok := g.CheckModule(ctx, dir, byDir[dir], emit)
		if !ok {
			pass = false
		}
		report.WriteString(text)
	}
	// The root modules that use a changed module: where the change lands.
	if text, ok := g.checkCallers(ctx, dirs, emit); text != "" {
		report.WriteString(text)
		if !ok {
			pass = false
		}
	}
	// The root modules that read a changed root module's state.
	if text, ok := g.checkStateReaders(dirs); text != "" {
		report.WriteString(text)
		if !ok {
			pass = false
		}
	}
	return report.String(), pass
}

// CheckModule runs every check on one module; files limits findings to
// those files (all files when empty).
func (g *Gate) CheckModule(ctx context.Context, dir string, files []string, emit func(agent.Event)) (string, bool) {
	rel := g.Env.Rel(dir)
	if rel == "." {
		rel = "root module"
	}
	cfg := g.E.Cfg.Gate
	stage := func(name, status, detail string) {
		if emit != nil {
			emit(agent.Event{Kind: agent.EvGate, GateStage: name, GateStatus: status, Text: detail})
		}
	}
	var found []gateFinding
	var passed []string
	relFiles := make([]string, 0, len(files))
	for _, f := range files {
		r, _ := filepath.Rel(dir, f)
		relFiles = append(relFiles, r)
	}

	// 1. Syntax and schema.
	stage("schema", "running", rel)
	schemaErrors := 0
	m, err := terraform.ScanModule(dir)
	if err == nil {
		loaded := g.E.SchemasFor(ctx, m)
		targets := files
		if len(targets) == 0 {
			for _, f := range m.Files {
				targets = append(targets, filepath.Join(dir, f))
			}
		}
		n := 0
		// Duplicate blocks across files: init would refuse the module.
		seen := map[string]string{}
		for _, group := range []struct {
			prefix string
			blocks []terraform.Block
		}{{"", m.Resources}, {"data.", m.DataSources}} {
			for _, b := range group.blocks {
				if terraform.IsOverrideFile(b.File) {
					continue
				}
				addr := group.prefix + b.Address()
				where := fmt.Sprintf("%s:%d", b.File, b.Line)
				if first, ok := seen[addr]; ok {
					n++
					found = append(found, gateFinding{blocking: true, text: fmt.Sprintf("schema: %s: %s is declared twice (first at %s); give one of them another name or remove it", where, addr, first)})
					continue
				}
				seen[addr] = where
			}
		}
		for _, f := range targets {
			if terraform.IsOverrideFile(f) {
				continue // partial blocks: required arguments live elsewhere
			}
			src, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			for _, i := range terraform.CheckFile(f, src, m, loaded) {
				if i.Severity == "error" {
					n++
					found = append(found, gateFinding{blocking: true, text: fmt.Sprintf("schema: %s:%d: %s", filepath.Base(f), i.Line, i.Message)})
				}
			}
			// Secrets the state would hold although the provider offers a
			// write-only argument or an ephemeral resource: a note.
			for _, i := range terraform.SecretsInState(f, src, m, loaded) {
				found = append(found, gateFinding{blocking: false, text: fmt.Sprintf("secret in state: %s:%d %s: %s", filepath.Base(f), i.Line, i.Address, i.Message)})
			}
		}
		schemaErrors = n
		if n == 0 {
			if len(loaded) > 0 {
				passed = append(passed, "schema")
			} else {
				passed = append(passed, "syntax")
			}
		}
	}
	if schemaErrors > 0 {
		stage("schema", "fail", fmt.Sprintf("%d schema error(s)", schemaErrors))
	} else {
		stage("schema", "pass", "")
	}

	// 2. terraform validate.
	validated := false
	if !cfg.Validate || g.E.Runner.Bin == nil {
		stage("validate", "skip", "")
	}
	if cfg.Validate && g.E.Runner.Bin != nil {
		stage("validate", "running", rel)
		res, err := g.E.Runner.ValidateCopy(ctx, g.E.Root, dir)
		switch {
		case err != nil && configInvalid(err.Error()):
			// init refused the configuration itself (duplicate blocks,
			// bad module sources, invalid syntax): that is a real error.
			stage("validate", "fail", "init rejected the configuration")
			found = append(found, gateFinding{blocking: true, text: "validate: init rejected the configuration: " + initErrors(err.Error())})
		case err != nil:
			stage("validate", "skip", "could not run: "+oneLine(err.Error(), 80))
			found = append(found, gateFinding{blocking: false, text: "validate could not run: " + oneLine(err.Error(), 300)})
		case !res.Valid:
			stage("validate", "fail", fmt.Sprintf("%d error(s)", res.Errors))
			for _, d := range res.Diagnostics {
				if d.Severity != "error" {
					continue
				}
				loc := ""
				if d.Range != nil {
					loc = fmt.Sprintf("%s:%d: ", d.Range.Filename, d.Range.Start.Line)
				}
				found = append(found, gateFinding{blocking: true, text: "validate: " + loc + d.Summary + ". " + oneLine(d.Detail, 300)})
			}
		default:
			stage("validate", "pass", "")
			passed = append(passed, "validate")
			validated = true
		}
	}

	// 2b. Offline plan with mocked providers: catches what validate cannot
	// (for_each over unknown values, index errors, preconditions) without
	// credentials. Runs only when validate passed.
	// When the module existed as the turn began, the plan is a virtual
	// plan: the module as the turn found it is applied with mocks and the
	// change planned on top. It checks the same, and it also shows what
	// the change does to the objects that existed.
	var vp *terraform.VirtualPlan
	if cfg.MockPlan != "off" && g.E.Runner.Bin != nil && m != nil && validated && ctx.Err() == nil {
		stage("plan", "running", "mocked providers")
		var why string
		vp, why = g.virtualPlanWhy(ctx, dir)
		if why != "" {
			found = append(found, gateFinding{blocking: false, relay: true, text: "plan: no comparison with the module as the turn found it (" + why +
				"), so no replacement of an existing object was checked. Say so in your answer, and check the change with a plan " +
				"against the deployed state (tf_plan with credentials, or sandbox_rehearse) before anyone applies it."})
		}
	}
	if vp != nil {
		var headErrors []string
		for _, e := range vp.Errors {
			if !strings.HasPrefix(e, "base version: ") {
				headErrors = append(headErrors, e)
			}
		}
		if len(headErrors) > 0 {
			stage("plan", "fail", fmt.Sprintf("%d error(s)", len(headErrors)))
			for _, e := range headErrors {
				block := cfg.MockPlan == "block" || mockTypeErrorRE.MatchString(e)
				text := "plan (mocked providers): " + e
				if !block {
					text += " (an offline plan with mock values: check whether this is a real problem before changing code)"
				}
				found = append(found, gateFinding{blocking: block, text: text})
			}
		} else {
			stage("plan", "pass", vp.Counts())
			passed = append(passed, "plan (mocked providers)")
		}
		found = append(found, g.virtualFindings(dir, vp)...)
		if !vp.Changes() && len(vp.Objects) > 0 {
			passed = append(passed, fmt.Sprintf("refactor proven: %s, nothing else changes", vp.Counts()))
		}
	}
	if vp == nil && cfg.MockPlan != "off" && g.E.Runner.Bin != nil && m != nil && validated && ctx.Err() == nil {
		mp := terraform.MockPlan(ctx, g.E.Runner, g.E.Root, dir, m)
		switch {
		case !mp.Ran:
			stage("plan", "skip", mp.Skipped)
		case mp.Passed:
			stage("plan", "pass", "")
			passed = append(passed, "plan (mocked providers)")
		default:
			stage("plan", "fail", fmt.Sprintf("%d error(s)", len(mp.Errors)))
			for _, e := range mp.Errors {
				// Type errors depend on the configuration, not on mock
				// values: they are real wherever the module is planned.
				block := cfg.MockPlan == "block" || mockTypeErrorRE.MatchString(e)
				text := "plan (mocked providers): " + e
				if !block {
					text += " (an offline plan with mock values: check whether this is a real problem before changing code)"
				}
				found = append(found, gateFinding{blocking: block, text: text})
			}
		}
	}

	// 2b'. The cost of the change, when Infracost is installed: over the
	// team's limits it blocks, otherwise the agent passes the change on.
	if m != nil && validated && ctx.Err() == nil && g.E.Cfg.Cost.Infracost != "off" && costAvailable() {
		stage("cost", "running", "Infracost")
		costFound, status, detail := g.budgetFindings(ctx, dir)
		found = append(found, costFound...)
		if status != "" {
			stage("cost", status, detail)
			if status == "pass" && g.E.Cfg.Cost.Limits() {
				passed = append(passed, "within the cost limits ("+detail+")")
			}
		} else {
			stage("cost", "skip", "")
		}
	}

	// 2c. Existing objects the change would destroy: renames without moved
	// blocks, count switched to for_each, resources moved into modules.
	if m != nil && ctx.Err() == nil {
		if risks := g.destroyRisks(ctx, dir); len(risks) > 0 {
			blocking := 0
			for _, r := range risks {
				if r.blocking {
					blocking++
				}
			}
			found = append(found, risks...)
			if blocking > 0 {
				stage("plan", "fail", fmt.Sprintf("%d existing object(s) would be destroyed or replaced", len(risks)))
			}
		}
		// Moved blocks the virtual plan suggests, unless the destroy
		// check already named the object.
		if vp != nil {
			for _, h := range vp.MoveHints {
				from := moveFrom(h)
				named := false
				for _, f := range found {
					if from != "" && strings.Contains(f.text, from) {
						named = true
						break
					}
				}
				if !named {
					found = append(found, gateFinding{blocking: false, text: "a destroyed object and a new one look like the same object; if so, add: " + strings.Join(strings.Fields(h), " ")})
				}
			}
		}
	}

	// 2d. Team standards: tags, regions, KMS keys and module sources, blocking.
	if m != nil && ctx.Err() == nil {
		if std := g.standardsFindings(ctx, dir, m, files); len(std) > 0 {
			found = append(found, std...)
			stage("standards", "fail", fmt.Sprintf("%d violation(s)", len(std)))
		} else if g.E.Cfg.Standards.Checked() {
			stage("standards", "pass", "")
			passed = append(passed, "team standards")
		}
	}

	// 2e. IAM wiring of workloads: a service that cannot assume its role
	// blocks; permissions a workload needs and its role lacks are notes.
	if m != nil && ctx.Err() == nil {
		iamFound, checked, netFound, netChecked := g.iamFindings(dir, files)
		if checked {
			found = append(found, iamFound...)
			status, detail := iamStage(iamFound)
			stage("iam", status, detail)
			if status == "pass" {
				passed = append(passed, "IAM wiring of the workloads")
			}
		}
		// The network wiring of workloads in a VPC: notes, since a route
		// or endpoint may come from outside the module.
		if netChecked {
			found = append(found, netFound...)
			if len(netFound) > 0 {
				stage("network", "note", fmt.Sprintf("%d workload(s) cannot reach services", len(netFound)))
			} else {
				stage("network", "pass", "")
				passed = append(passed, "network wiring of the workloads")
			}
		}
	}

	// 3. Structure: version pins, module interface, naming. Suggestions
	// only, limited to the changed files.
	if m != nil {
		child := false
		if abs, err := filepath.Abs(dir); err == nil {
			for _, wm := range g.E.Workspace().Modules {
				if wm.Dir == abs && len(wm.UsedBy) > 0 {
					child = true
				}
			}
		}
		inScope := map[string]bool{}
		for _, f := range relFiles {
			inScope[f] = true
		}
		var notes []string
		for _, is := range terraform.CheckStructure(m, child) {
			if len(relFiles) > 0 && !inScope[is.File] {
				continue
			}
			loc := is.File
			if is.Line > 0 {
				loc = fmt.Sprintf("%s:%d", is.File, is.Line)
			}
			notes = append(notes, fmt.Sprintf("structure: %s: %s", loc, is.Message))
		}
		// New resources that depart from the project's habits: the tags
		// and names the rest of the code uses.
		if old, ok := g.resourcesAtTurnStart(dir); ok {
			for _, n := range terraform.LearnConventions(g.E.Workspace()).NewResourceNotes(m, old) {
				notes = append(notes, "convention: "+n)
			}
		}
		if len(notes) > 8 {
			notes = append(notes[:8], fmt.Sprintf("structure: and %d more suggestions", len(notes)-8))
		}
		for _, n := range notes {
			found = append(found, gateFinding{blocking: false, text: n})
		}
		if len(notes) > 0 {
			stage("structure", "note", fmt.Sprintf("%d suggestion(s)", len(notes)))
		} else {
			stage("structure", "pass", "")
		}
	}

	// 4. Lint and security scanners, limited to the changed files.
	if (cfg.Lint || cfg.Security) && ctx.Err() == nil {
		inGate := map[string]bool{}
		for _, n := range cfg.Scanners {
			inGate[n] = true
		}
		var only []string
		for _, s := range scan.All() {
			if len(cfg.Scanners) > 0 && !inGate[s.Name()] {
				continue
			}
			if len(cfg.Scanners) == 0 && !s.DefaultOn() {
				continue
			}
			if s.Name() == "tflint" && !cfg.Lint {
				continue
			}
			if s.Name() != "tflint" && !cfg.Security {
				continue
			}
			only = append(only, s.Name())
		}
		opts := g.E.ScanOptions(only)
		if d, err := time.ParseDuration(cfg.ScanTimeout); err == nil && d > 0 {
			opts.Env.Timeout = d
		}
		run, _ := scan.Select(opts)
		if len(run) == 0 {
			stage("scan", "skip", "")
		}
		if len(run) > 0 {
			names := make([]string, 0, len(run))
			for _, s := range run {
				names = append(names, s.Name())
			}
			stage("scan", "running", strings.Join(names, ", "))
			rep := g.E.Scan(ctx, dir, opts)
			min := cfg.FailOn
			if min == "" {
				min = "high"
			}
			blocking := 0
			var firstBlocking string
			shown := scan.Filter(rep.Findings, "medium", relFiles)
			keys := map[string]string{}
			keyOf := func(f scan.Finding) string { return f.Tool + "|" + f.RuleID + "|" + f.Resource + "|" + f.File }
			for _, f := range shown {
				keys[keyOf(f)] = f.File
			}
			isNew, resolved := g.compareRound(dir, keys, relFiles)
			if resolved > 0 {
				passed = append(passed, fmt.Sprintf("%d finding(s) resolved since the last check", resolved))
			}
			// A finding the module had when the turn began is not this
			// turn's to fix, even in a file the turn edited: fixing it
			// changes what the user did not ask about, and some fixes
			// replace deployed objects (encrypting an existing database).
			var before map[string]bool
			for _, f := range shown {
				if scan.AtLeast(f.Severity, min) && f.ConfirmedAt(min) {
					before = g.turnStartFindings(ctx, dir, opts)
					break
				}
			}
			for _, f := range shown {
				// A finding blocks when the built-in policy pack or TFLint
				// rate it at the threshold themselves, when two scanners do,
				// or when any tool rates it critical. A single scanner's high
				// rating is often a matter of taste (for example customer
				// managed keys everywhere) and stays a note, even when another
				// tool reports the same problem at a lower severity.
				// TFLint errors are correctness checks (invalid instance types,
				// sizes, versions), not security opinions, so they block alone.
				consensus := f.ConfirmedAt(min)
				existed := hadFinding(before, f)
				isBlocking := scan.AtLeast(f.Severity, min) && consensus && !existed
				if isBlocking {
					blocking++
					if firstBlocking == "" {
						firstBlocking = f.Title
						if f.Resource != "" {
							firstBlocking += " (" + f.Resource + ")"
						}
					}
				}
				loc := f.File
				if f.Line > 0 {
					loc = fmt.Sprintf("%s:%d", f.File, f.Line)
				}
				id := f.Tool + " " + f.RuleID
				if len(f.Also) > 0 {
					id += ", " + strings.Join(f.Also, ", ")
				}
				tool := f.Tool
				if tool == "policy" {
					tool = "policy-pack"
				}
				text := fmt.Sprintf("%s [%s] %s %s: %s (%s)", tool, f.SeverityText(), loc, f.Resource, f.Title, id)
				if scan.AtLeast(f.Severity, min) && !consensus {
					text += " Only one scanner rates it " + f.Severity + ": fix it if it applies here, otherwise accept it."
				}
				if isNew[keyOf(f)] {
					text = "NEW since the last check (did a fix introduce it?) " + text
				}
				if existed && scan.AtLeast(f.Severity, min) {
					text = "EXISTED before this turn " + text + " Not caused by this change: mention it to the user and leave it unless they ask; a fix can replace deployed objects."
				}
				if f.Resolution != "" {
					text += " Fix: " + oneLine(f.Resolution, 160)
				}
				found = append(found, gateFinding{blocking: isBlocking, text: text, relay: existed && scan.AtLeast(f.Severity, min) && !isBlocking})
			}
			for _, e := range rep.Expired {
				found = append(found, gateFinding{blocking: false, text: "expired exception: " + e})
			}
			for _, c := range rep.Compensated {
				found = append(found, gateFinding{blocking: false, text: "left out as scanner noise: " + c})
			}
			for tool, e := range rep.Errors {
				found = append(found, gateFinding{blocking: false, text: tool + " could not run: " + oneLine(e, 200)})
			}
			switch {
			case blocking == 0 && len(rep.Ran) == 0:
				// No scanner ran (all failed or timed out): nothing passed.
				stage("scan", "skip", "no scanner could run")
			case blocking == 0:
				passed = append(passed, "security ("+strings.Join(rep.Ran, ", ")+")")
				stage("scan", "pass", fmt.Sprintf("%d note(s)", len(shown)))
			default:
				stage("scan", "fail", fmt.Sprintf("%d blocking, e.g. %s", blocking, firstBlocking))
			}
		}
	}

	// 5. New suppression comments must carry a reason. New means not in
	// the file before the turn, or, for a review or a check outside a
	// turn, not in the file at the base revision.
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		orig, known := g.before(ctx, f)
		for i, line := range strings.Split(string(src), "\n") {
			mm := suppressionRE.FindStringSubmatch(line)
			if mm == nil || strings.Contains(orig, strings.TrimSpace(line)) {
				continue
			}
			if !known && !strings.Contains(strings.ToUpper(mm[1]), "TFY-GEN-") {
				// Nothing tells old from new (no turn, no git): suppressions
				// are listed, not blamed.
				found = append(found, gateFinding{blocking: false, text: fmt.Sprintf("suppression: %s:%d %s", filepath.Base(f), i+1, strings.TrimSpace(mm[1]))})
				continue
			}
			reason := strings.TrimSpace(strings.TrimLeft(mm[2], ":# -"))
			if strings.Contains(mm[1], "checkov:skip=") && strings.Contains(mm[1], ":") {
				parts := strings.SplitN(strings.TrimPrefix(mm[1], "checkov:skip="), ":", 2)
				if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
					reason = parts[1]
				}
			}
			switch {
			case strings.Contains(strings.ToUpper(mm[1]), "TFY-GEN-"):
				// No requirement justifies secrets in code: move them out.
				found = append(found, gateFinding{blocking: true, text: fmt.Sprintf("suppression: %s:%d suppresses a secret in code (%s). Secrets cannot be accepted this way, even when the user named the value: generate it (random_password), read it from a secret store, or pass it as a sensitive variable without a default, and tell the user why.", filepath.Base(f), i+1, strings.TrimSpace(mm[1]))})
			case len(reason) < 8:
				found = append(found, gateFinding{blocking: true, text: fmt.Sprintf("suppression: %s:%d adds %q without a reason. Fix the finding instead, or state why it does not apply.", filepath.Base(f), i+1, strings.TrimSpace(mm[1]))})
			default:
				ask := "Make sure the user agrees."
				if g.Review {
					ask = "Check that the reason holds."
				}
				found = append(found, gateFinding{blocking: false, relay: !g.Review, text: fmt.Sprintf("suppression: %s:%d %s (reason: %s). %s", filepath.Base(f), i+1, strings.TrimSpace(mm[1]), oneLine(reason, 100), ask)})
			}
		}
	}

	blockingCount := 0
	for _, f := range found {
		if f.blocking {
			blockingCount++
		}
	}

	// 6. Deployability in the local AWS sandbox, last and only when nothing
	// else blocks: an apply that fails in an emulator for a broken
	// configuration would only repeat what the earlier stages said.
	if (cfg.Deploy == "note" || cfg.Deploy == "block") && m != nil && blockingCount == 0 && ctx.Err() == nil {
		d := g.deployStage(ctx, dir, m, cfg.Deploy == "block", stage)
		stage("deploy", d.status, d.detail)
		if d.passed != "" {
			passed = append(passed, d.passed)
		}
		for _, f := range d.findings {
			found = append(found, f)
			if f.blocking {
				blockingCount++
			}
		}
	}
	if blockingCount > 0 {
		stage("done", "fail", fmt.Sprintf("%d to fix in %s", blockingCount, rel))
	} else {
		stage("done", "pass", rel)
	}
	var b strings.Builder
	if len(found) > 0 {
		b.WriteString(gateGuidance)
	}
	label := strings.Join(relFiles, ", ")
	if label == "" {
		label = "all files"
	}
	fmt.Fprintf(&b, "Module %s (%s):\n", rel, label)
	ok := true
	for _, f := range found {
		mark := "  note: "
		switch {
		case f.blocking:
			mark = "  MUST FIX: "
			ok = false
		case f.relay:
			mark = "  " + agent.GateRelayMark
		}
		b.WriteString(mark + f.text + "\n")
	}
	if len(passed) > 0 {
		b.WriteString("  passed: " + strings.Join(passed, ", ") + "\n")
	}
	return b.String(), ok
}

// configInvalid reports whether an init failure comes from the
// configuration rather than from the network or the registry.
func configInvalid(msg string) bool {
	return strings.Contains(msg, "must be valid before initialization") ||
		strings.Contains(msg, "Duplicate resource") || strings.Contains(msg, "Duplicate provider") ||
		strings.Contains(msg, "Invalid module source") || strings.Contains(msg, "Argument or block definition required")
}

// initErrors extracts the "Error:" lines of an init failure.
func initErrors(msg string) string {
	var errs []string
	for _, l := range strings.Split(msg, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "Error: ") && !strings.Contains(l, "encountered problems during initialisation") {
			errs = append(errs, strings.TrimPrefix(l, "Error: "))
		}
	}
	if len(errs) == 0 {
		return oneLine(msg, 300)
	}
	return oneLine(strings.Join(errs, "; "), 400)
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n-3] + "..."
	}
	return s
}

// CheckTool runs the quality gate on demand.
type CheckTool struct{ G *Gate }

func (CheckTool) Name() string { return "tf_check" }
func (CheckTool) Description() string {
	return "Run the full quality gate on a module now: syntax and provider schema, terraform validate, structure checks, an offline " +
		"plan with mocked providers (catches plan-time errors without credentials), objects the change would destroy, tflint, " +
		"security scanners and a check for unexplained suppression comments. Returns what must be fixed and what passed."
}
func (CheckTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"dir":{"type":"string"},"files":{"type":"array","items":{"type":"string"},"description":"Limit to these files (relative to dir)"}},"additionalProperties":false}`)
}
func (CheckTool) Kind() tools.Kind { return tools.KindExecute }
func (t CheckTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Dir string `json:"dir"`
	}
	_ = tools.Decode(input, &in)
	abs, _ := env.Resolve(in.Dir)
	a := tools.Action{Tool: "tf_check", Kind: tools.KindExecute, Risk: tools.RiskSafe, Summary: "Quality gate for " + env.Rel(abs), Target: env.Rel(abs), RuleHint: "tf_check"}
	if _, err := os.Stat(filepath.Join(abs, ".terraform")); err != nil {
		a.Risk = tools.RiskNormal
		a.Reasons = []string{"runs terraform init -backend=false for validate (downloads providers)"}
	}
	return a, nil
}

func (t CheckTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir   string   `json:"dir"`
		Files []string `json:"files"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	dir, _, err := t.G.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	var files []string
	for _, f := range in.Files {
		files = append(files, filepath.Join(dir, f))
	}
	emit := func(ev agent.Event) {
		if env.Emit != nil {
			env.Emit(tools.Progress{CallID: env.CallID, Text: ev.Text + "\n"})
		}
	}
	text, ok := t.G.CheckModule(ctx, dir, files, emit)
	summary := "gate passed"
	if !ok {
		summary = "gate found issues"
	}
	return &tools.Result{Content: env.Limit(text), Summary: summary, IsError: false}
}

// mockTypeErrorRE finds plan errors about the type of a for_each value,
// which mock values cannot cause (a list where a set or map is needed).
var mockTypeErrorRE = regexp.MustCompile(`(?s)Invalid for_each (set )?argument.*you have provided a (value of type|set containing type)`)

// before returns a file's content before the change: from the turn's
// checkpoints, else from git at the base revision (HEAD by default); a
// file git does not have at that revision is new. known is false when
// neither can tell.
func (g *Gate) before(ctx context.Context, f string) (string, bool) {
	if g.Env != nil && g.Env.Checkpoints != nil {
		if orig, _, tracked := g.Env.Checkpoints.Original(f); tracked {
			return orig, true
		}
	}
	real, err := filepath.EvalSymlinks(f)
	if err != nil {
		return "", false
	}
	dir := filepath.Dir(real)
	top, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", false
	}
	root := strings.TrimSpace(string(top))
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	ref := g.BaseRef
	if ref == "" {
		ref = "HEAD"
	}
	if exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--verify", "--quiet", ref).Run() != nil {
		return "", true // no commits yet: everything is new
	}
	data, err := exec.CommandContext(ctx, "git", "-C", root, "show", ref+":"+filepath.ToSlash(rel)).Output()
	if err != nil {
		return "", true // not in the base revision: a new file
	}
	return string(data), true
}

// gateGuidance tells the agent how to work through a report; people who
// run the check themselves get the report without it (UserReport).
const gateGuidance = "Priorities: first fix functional errors (schema, validate, plan, deploy), then MUST FIX security findings in what you changed. " +
	"Notes are suggestions: mention them to the user and change code only when the fix is small and keeps the requested behavior. " +
	"If a rule conflicts with an explicit requirement, keep the requirement and accept the finding with a comment directly above the resource: " +
	"# terrafy:ignore:<any of its rule ids> <reason>. One such comment covers every scanner that reported the problem; then tell the user.\n"

// UserReport is a quality gate report without the guidance meant for the
// agent.
func UserReport(text string) string {
	return strings.Replace(text, gateGuidance, "", 1)
}

// isWorkflowFile reports whether abs is a GitHub Actions workflow.
func isWorkflowFile(abs string) bool {
	slash := filepath.ToSlash(abs)
	return strings.Contains(slash, "/.github/workflows/") && (strings.HasSuffix(slash, ".yml") || strings.HasSuffix(slash, ".yaml"))
}

// workflowNotes checks a written workflow for the CI mistakes the
// Terraform guides warn about (cicheck).
func workflowNotes(abs string) string {
	src, err := os.ReadFile(abs)
	if err != nil {
		return ""
	}
	fs, err := cicheck.Check(src)
	if err != nil {
		return "The workflow is not valid YAML: " + err.Error()
	}
	if len(fs) == 0 {
		return "CI check passed: actions pinned to commits, no long-lived cloud keys, no applies of unreviewed code."
	}
	lines := make([]string, 0, len(fs))
	for _, f := range fs {
		lines = append(lines, fmt.Sprintf("  line %d: %s %s: %s", f.Line, f.Severity, f.ID, f.Message))
	}
	return "CI check of " + filepath.Base(abs) + " found problems; fix the high ones before you finish:\n" + strings.Join(lines, "\n")
}
