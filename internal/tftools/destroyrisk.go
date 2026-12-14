package tftools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/terraform"
)

// existingFor describes what exists before the current change of dir:
// the local state file when there is one, else the module as of the last
// git commit, else the files as they were when this turn began.
func (g *Gate) existingFor(ctx context.Context, dir string) (terraform.Existing, bool) {
	if st := filepath.Join(dir, "terraform.tfstate"); fileExists(st) {
		if ex, err := terraform.ExistingFromState(st); err == nil {
			return ex, true
		}
	}
	ref := g.BaseRef
	if ref == "" {
		ref = "HEAD"
	}
	if ex, ok := gitExisting(ctx, dir, ref); ok {
		return ex, true
	}
	if g.Env == nil || g.Env.Checkpoints == nil {
		return terraform.Existing{}, false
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
	args := []string{"-C", root, "ls-tree", "--name-only", ref}
	if prefix != "" {
		args = append(args, "--", prefix) // git rejects an empty pathspec
	}
	list, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return terraform.Existing{}, false // no commits yet
	}
	files := map[string][]byte{}
	for _, name := range strings.Split(strings.TrimSpace(string(list)), "\n") {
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
	ex, ok := g.existingFor(ctx, dir)
	if !ok {
		return nil
	}
	risks, err := terraform.DestroyRisks(dir, ex)
	if err != nil || len(risks) == 0 {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.riskSeen == nil {
		g.riskSeen = map[string]bool{}
	}
	var out []gateFinding
	for _, r := range risks {
		if g.Review {
			// People read reviews; deleting on purpose is common in pull
			// requests, so this warns without failing the check.
			out = append(out, gateFinding{false, "destroy: " + r.Message})
			continue
		}
		key := dir + "\x00" + r.Address
		if g.riskSeen[key] {
			out = append(out, gateFinding{false, "destroy: " + r.Message + " Kept after the warning, so it is treated as intended: say so in your answer."})
			continue
		}
		g.riskSeen[key] = true
		out = append(out, gateFinding{true, "destroy: " + r.Message + " If destroying it is intended (the user asked to delete it), keep the change and say so in your answer."})
	}
	return out
}
