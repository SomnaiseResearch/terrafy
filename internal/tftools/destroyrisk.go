package tftools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// existingFor describes what exists before the current change of dir: the
// local state file when the module keeps its state there, else what the
// module declared at the git base revision together with the files as they
// were when this turn began. Both count: a module first written in an
// earlier turn is not in git yet, and a commit made in this turn moves
// HEAD past the objects the turn removed.
func (g *Gate) existingFor(ctx context.Context, dir string) (terraform.Existing, bool) {
	if st := filepath.Join(dir, "terraform.tfstate"); fileExists(st) && !remoteBackend(dir) {
		if ex, err := terraform.ExistingFromState(st); err == nil {
			return ex, true
		}
	}
	ref := g.BaseRef
	if ref == "" {
		ref = "HEAD"
	}
	ex, ok := gitExisting(ctx, dir, ref)
	if session, sok := g.sessionExisting(dir); sok {
		if !ok || (len(ex.Resources) == 0 && len(ex.Instances) == 0) {
			return session, true
		}
		ex = mergeExisting(ex, session)
	}
	return ex, ok || len(ex.Resources) > 0 || len(ex.Instances) > 0
}

// remoteBackend reports whether the module keeps its state elsewhere: a
// terraform.tfstate left next to it is then stale, not the truth.
func remoteBackend(dir string) bool {
	m, err := terraform.ScanModule(dir)
	return err == nil && m.Backend != "" && m.Backend != "local"
}

// sessionExisting is the module as it was when this turn began: the
// turn's snapshot of the project's Terraform files when there is one,
// which also knows files the shell moved or deleted, else the files this
// turn changed with the file tools.
func (g *Gate) sessionExisting(dir string) (terraform.Existing, bool) {
	if g.Env == nil || g.Env.Checkpoints == nil {
		return terraform.Existing{}, false
	}
	if tree, ok := g.Env.Checkpoints.Tree(); ok {
		files := map[string][]byte{}
		for path, data := range tree {
			if filepath.Dir(path) == filepath.Clean(dir) && strings.HasSuffix(path, ".tf") {
				files[path] = data
			}
		}
		if len(files) == 0 {
			return terraform.Existing{}, false
		}
		return terraform.ExistingFromSources("session", files), true
	}
	originals := g.Env.Checkpoints.OriginalsIn(dir)
	if len(originals) == 0 {
		return terraform.Existing{}, false
	}
	files := map[string][]byte{}
	current, _ := filepath.Glob(filepath.Join(dir, "*.tf"))
	for _, f := range current {
		if _, changed := originals[f]; changed {
			continue
		}
		if data, err := os.ReadFile(f); err == nil {
			files[f] = data
		}
	}
	for f, orig := range originals {
		if orig != nil && strings.HasSuffix(f, ".tf") {
			files[f] = []byte(*orig)
		}
	}
	return terraform.ExistingFromSources("session", files), true
}

// mergeExisting adds what only b knows to a.
func mergeExisting(a, b terraform.Existing) terraform.Existing {
	if a.Resources == nil {
		a.Resources = map[string]string{}
	}
	for addr, mode := range b.Resources {
		if _, ok := a.Resources[addr]; !ok {
			a.Resources[addr] = mode
		}
	}
	for _, inst := range b.Instances {
		if !slices.Contains(a.Instances, inst) {
			a.Instances = append(a.Instances, inst)
		}
	}
	for _, mod := range b.Modules {
		if !slices.Contains(a.Modules, mod) {
			a.Modules = append(a.Modules, mod)
		}
	}
	return a
}

// gitExisting reads the module's .tf files at the git revision ref.
func gitExisting(ctx context.Context, dir, ref string) (terraform.Existing, bool) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return terraform.Existing{}, false
	}
	top, err := exec.CommandContext(ctx, "git", "-C", real, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return terraform.Existing{}, false
	}
	root := strings.TrimSpace(string(top))
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || strings.HasPrefix(rel, "..") {
		return terraform.Existing{}, false
	}
	prefix := ""
	if rel != "." {
		prefix = filepath.ToSlash(rel) + "/"
	}
	// -z: names with non-ASCII characters come unquoted, as git show needs.
	args := []string{"-C", root, "ls-tree", "-z", "--name-only", ref}
	if prefix != "" {
		args = append(args, "--", prefix) // git rejects an empty pathspec
	}
	list, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return terraform.Existing{}, false // no commits yet
	}
	files := map[string][]byte{}
	for _, name := range strings.Split(string(list), "\x00") {
		if !strings.HasSuffix(name, ".tf") {
			continue
		}
		data, err := exec.CommandContext(ctx, "git", "-C", root, "show", ref+":"+name).Output()
		if err == nil {
			files[name] = data
		}
	}
	ex := terraform.ExistingFromSources("git", files)
	ex.Where = "the last commit"
	if ref != "HEAD" {
		ex.Where = "the base of this branch"
	}
	return ex, true
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// destroyRisks lists the objects the change in dir would destroy. A risk
// blocks the first time the gate reports it; when the agent finishes again
// without changing it, the destroy is taken as intended and becomes a note
// for the answer.
func (g *Gate) destroyRisks(ctx context.Context, dir string) []gateFinding {
	risks, existed, ok := g.offlineRisks(ctx, dir)
	if !ok {
		ex, found := g.existingFor(ctx, dir)
		if !found {
			return nil
		}
		var err error
		risks, err = terraform.DestroyRisks(dir, ex)
		if err != nil {
			return nil
		}
	}
	if len(risks) == 0 {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.riskSeen == nil {
		g.riskSeen = map[string]bool{}
	}
	var out []gateFinding
	for _, r := range risks {
		if existed[r.Address] {
			// The code and the state differed before the turn began:
			// an unapplied change or drift, not this change.
			out = append(out, gateFinding{blocking: false, relay: true, text: "destroy: " + r.Message + " A plan of the module as the turn found it does the same: the code and the state differed before this change (an unapplied change or drift). Not caused by this change: tell the user before anyone applies."})
			continue
		}
		if g.Review {
			// People read reviews; deleting on purpose is common in pull
			// requests, so this warns without failing the check.
			out = append(out, gateFinding{blocking: false, text: "destroy: " + r.Message})
			continue
		}
		key := dir + "\x00" + r.Address
		if g.riskSeen[key] {
			out = append(out, gateFinding{blocking: false, relay: true, text: "destroy: " + r.Message + " Kept after the warning, so it is treated as intended: say so in your answer."})
			continue
		}
		g.riskSeen[key] = true
		out = append(out, gateFinding{blocking: true, text: "destroy: " + r.Message + " If destroying it is intended (the user asked to delete it), keep the change and say so in your answer."})
	}
	return out
}

var moveHintRE = regexp.MustCompile(`from = (\S+)\s+to\s+= (\S+)`)

// offlineRisks plans the module offline against its local state file when
// there is one: exact where the static comparison guesses, and it also sees
// replacements that changed arguments force. ok is false when no such plan
// is possible (no local state, other providers, data sources that need the
// cloud), and the static comparison is used instead.
func (g *Gate) offlineRisks(ctx context.Context, dir string) ([]terraform.DestroyRisk, map[string]bool, bool) {
	state, has := terraform.LocalState(dir)
	if !has || g.E.Runner.Bin == nil {
		return nil, nil, false
	}
	m, err := terraform.ScanModule(dir)
	if err != nil {
		return nil, nil, false
	}
	out := filepath.Join(g.E.Home, "plans", "offline-"+sanitize(dir))
	res, err := g.E.Runner.OfflineStatePlan(ctx, g.E.Root, dir, out, m, terraform.PlanOptions{})
	if err != nil {
		return nil, nil, false
	}
	risks := offlineDestroyRisks(res)
	if len(risks) == 0 {
		return nil, nil, true
	}
	return risks, g.turnStartDestroys(ctx, dir, state), true
}

// turnStartDestroys plans the module as the turn found it against the
// same state and returns the addresses that plan destroys or replaces too,
// or nil when there is no record of the turn's start or it does not plan.
func (g *Gate) turnStartDestroys(ctx context.Context, dir, state string) map[string]bool {
	if g.Env == nil || g.Env.Checkpoints == nil {
		return nil
	}
	tree, ok := g.Env.Checkpoints.Tree()
	if !ok {
		return nil
	}
	rel, err := filepath.Rel(g.E.Root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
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
	baseDir := filepath.Join(baseRoot, rel)
	data, err := os.ReadFile(state)
	if err != nil || os.WriteFile(filepath.Join(baseDir, "terraform.tfstate"), data, 0o600) != nil {
		return nil
	}
	m, err := terraform.ScanModule(baseDir)
	if err != nil || len(m.Files) == 0 {
		return nil
	}
	out := filepath.Join(g.E.Home, "plans", "offline-base-"+sanitize(dir))
	res, err := g.E.Runner.OfflineStatePlan(ctx, baseRoot, baseDir, out, m, terraform.PlanOptions{})
	if err != nil {
		return nil
	}
	found := map[string]bool{}
	for _, r := range offlineDestroyRisks(res) {
		found[r.Address] = true
	}
	return found
}

// offlineDestroyRisks names the objects of the state an offline plan
// destroys or replaces.
func offlineDestroyRisks(res *terraform.PlanResult) []terraform.DestroyRisk {
	// The plan pairs deletes with creates that look like the same object.
	hintFor := map[string]string{}
	for _, h := range res.Analysis.MoveHints {
		if m := moveHintRE.FindStringSubmatch(h); m != nil {
			hintFor[m[1]] = "moved { from = " + m[1] + " to = " + m[2] + " }"
		}
	}
	var risks []terraform.DestroyRisk
	for _, c := range res.Analysis.Changes {
		switch c.Action {
		case "delete":
			fix := "If it was renamed or moved into a module, add moved { from = " + c.Address + " to = <new address> }"
			if h, ok := hintFor[c.Address]; ok {
				fix = "The plan creates a matching object at a new address; if it is the same, add " + h
			}
			risks = append(risks, terraform.DestroyRisk{Address: c.Address, Message: c.Address + " is in the state, and a plan against it destroys it. " +
				fix + "; to stop managing it without destroying it, add removed { from = " + c.Address + " } with lifecycle { destroy = false }."})
		case "replace":
			why := "a changed argument forces a new resource"
			if len(c.ReplacePaths) > 0 {
				why = strings.Join(c.ReplacePaths, ", ") + " forces a new resource"
			}
			risks = append(risks, terraform.DestroyRisk{Address: c.Address, Message: c.Address + " is in the state, and a plan against it replaces it (destroys and creates it again): " + why +
				". Keep the old value unless replacing it is intended; for data stores that means data loss."})
		}
	}
	return risks
}
