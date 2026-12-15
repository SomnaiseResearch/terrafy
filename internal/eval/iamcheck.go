package eval

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/iamref"
	"github.com/SomnaiseResearch/terrafy/internal/policy"
)

// iamActionFindings returns TFY-AWS-024 findings for IAM actions that do
// not exist, as the gate reports them: an action AWS does not know grants
// nothing. Offline it returns nothing.
func iamActionFindings(ctx context.Context, in *policy.Input) []string {
	uses := iamref.Actions(in)
	if len(uses) == 0 {
		return nil
	}
	actions := make([]string, 0, len(uses))
	for _, u := range uses {
		actions = append(actions, u.Action)
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ref := iamref.New(filepath.Join(evalHome(), "cache", "iam-reference"))
	problems, err := ref.Check(cctx, actions)
	if err != nil || ref.Stale() {
		return nil // unverifiable: an old copy must not fail a run
	}
	bad := map[string]bool{}
	for _, p := range problems {
		bad[p.Action] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, u := range uses {
		key := u.Address + " " + u.Action
		if bad[u.Action] && !seen[key] {
			seen[key] = true
			out = append(out, "TFY-AWS-024 "+key)
		}
	}
	return out
}

// evalHome is Terrafy's home directory for caches.
func evalHome() string {
	if home := os.Getenv("TERRAFY_HOME"); home != "" {
		return home
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".terrafy")
}
