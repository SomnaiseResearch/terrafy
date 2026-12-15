package scan

import (
	"context"
	"github.com/SomnaiseResearch/terrafy/internal/iamref"
	"path/filepath"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
)

// Policy runs the built-in Rego policy pack in process. It needs no
// installed tool and no credentials.
type Policy struct{}

func (Policy) Name() string    { return "policy" }
func (Policy) Binary() string  { return "" }
func (Policy) DefaultOn() bool { return true }

func (Policy) Scan(ctx context.Context, _ string, dir string, env Env) ([]Finding, error) {
	profile := env.PolicyProfile
	if profile == "" {
		profile = "baseline"
	}
	if profile == "off" {
		return nil, nil
	}
	var eng *policy.Engine
	var err error
	if len(env.PolicyDirs) > 0 {
		eng, err = policy.New(ctx, env.PolicyDirs)
	} else {
		eng, err = policy.Default(ctx)
	}
	if err != nil {
		return nil, err
	}
	in, err := policy.FromConfig(dir)
	if err != nil {
		return nil, err
	}
	// Suppressed findings too: Run applies terrafy:ignore comments after
	// the merge, so the pack's rule id accepts the whole group.
	fs, err := eng.EvalWithIgnored(ctx, in, profile)
	if err != nil {
		return nil, err
	}
	out := make([]Finding, 0, len(fs))
	if env.IAMActions && env.CacheDir != "" {
		out = append(out, iamActionFindings(ctx, in, dir, filepath.Join(env.CacheDir, "iam-reference"))...)
	}
	for _, f := range fs {
		desc := f.Title
		if f.Reference != "" {
			desc += " (" + f.Reference + ")"
		}
		out = append(out, Finding{
			RuleID:      f.ID,
			Title:       f.Title,
			Severity:    f.Severity,
			File:        filepath.Join(dir, f.File),
			Line:        f.Line,
			Resource:    f.Address,
			Description: desc,
			Resolution:  f.Fix,
		})
	}
	return out, nil
}

// iamActionFindings reports IAM actions that do not exist (TFY-AWS-024).
// Without the service reference (offline) it reports nothing.
func iamActionFindings(ctx context.Context, in *policy.Input, dir, cacheDir string) []Finding {
	uses := iamref.Actions(in)
	if len(uses) == 0 {
		return nil
	}
	ignored := map[string]bool{}
	for _, r := range in.Resources {
		for _, id := range r.Ignored {
			if id == "TFY-AWS-024" {
				ignored[r.Address] = true
			}
		}
	}
	var actions []string
	for _, u := range uses {
		actions = append(actions, u.Action)
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ref := iamref.New(cacheDir)
	problems, err := ref.Check(cctx, actions)
	if err != nil {
		return nil
	}
	// Checked against an old copy because the reference could not be
	// fetched: still worth reporting, but not as a blocker.
	severity, note := "high", ""
	if ref.Stale() {
		severity, note = "medium", " The AWS reference could not be fetched, so this used an older copy and may be out of date."
	}
	bad := map[string]iamref.Problem{}
	for _, p := range problems {
		bad[p.Action] = p
	}
	var out []Finding
	seen := map[string]bool{}
	for _, u := range uses {
		p, ok := bad[u.Action]
		if !ok || ignored[u.Address] || seen[u.Address+"|"+u.Action] {
			continue
		}
		fix := "An action AWS does not know grants nothing, and the workload fails with AccessDenied. Use the action that authorizes the operation (the AWS service authorization reference lists them)."
		if p.Hint != "" {
			fix = p.Hint + " " + fix
		}
		seen[u.Address+"|"+u.Action] = true
		out = append(out, Finding{
			RuleID:      "TFY-AWS-024",
			Title:       "IAM action " + u.Action + " does not exist",
			Severity:    severity,
			File:        filepath.Join(dir, u.File),
			Line:        u.Line,
			Resource:    u.Address,
			Description: p.Message + " (checked against the AWS service authorization reference)." + note,
			Resolution:  fix,
		})
	}
	return out
}
