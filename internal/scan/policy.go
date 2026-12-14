package scan

import (
	"context"
	"path/filepath"

	"github.com/SomnaiseResearch/terra/internal/policy"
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
	fs, err := eng.Eval(ctx, in, profile)
	if err != nil {
		return nil, err
	}
	out := make([]Finding, 0, len(fs))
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
