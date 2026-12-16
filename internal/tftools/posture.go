package tftools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
	"github.com/SomnaiseResearch/terrafy/internal/scan"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// deployedScan checks what is deployed: the policy pack against the
// values the states of the root modules hold. The code scan sees
// cidr_blocks = var.ssh_cidrs; the state holds the CIDRs the variable
// files gave it.
func (t ScanTool) deployedScan(ctx context.Context, env *tools.Env, dir string, remote bool, workspace, min string) *tools.Result {
	if workspace != "" && (strings.ContainsAny(workspace, `/\`) || workspace == "." || workspace == "..") {
		return tools.Errorf("%q is not a workspace name", workspace)
	}
	var dirs []string
	if dir != "" {
		abs, inside := env.Resolve(dir)
		if !inside {
			return tools.Errorf("%s is outside the project", dir)
		}
		dirs = append(dirs, abs)
	} else {
		for _, m := range t.E.Workspace().Modules {
			if m.Root {
				dirs = append(dirs, m.Dir)
			}
		}
	}
	eng, err := t.policyEngine(ctx)
	if err != nil {
		return tools.Errorf("the policy pack: %v", err)
	}
	profile := t.E.Cfg.Policy.Profile
	if profile == "" {
		profile = "baseline"
	}
	if min == "" {
		min = t.E.Cfg.Scanners.MinSeverity
	}
	if min == "" {
		min = "low"
	}
	ws := t.E.Workspace()
	var b strings.Builder
	total, states, critical, high := 0, 0, 0, 0
	var skipped []string
	for _, d := range dirs {
		statePath, cleanup, why := QueryTool(t).stateOf(ctx, d, remote, workspace)
		if statePath == "" {
			if why != "" {
				skipped = append(skipped, rootName(env.Rel(d))+" ("+why+")")
			}
			continue
		}
		objs, err := terraform.DeployedObjects(statePath)
		cleanup()
		if err != nil {
			skipped = append(skipped, rootName(env.Rel(d))+" ("+err.Error()+")")
			continue
		}
		states++
		in := policy.FromState(toPolicyObjects(objs))
		where := map[string]terraform.Location{}
		ignoredByCode(ws, d, in, where)
		fs, err := eng.Eval(ctx, in, profile)
		if err != nil {
			return tools.Errorf("the policy pack: %v", err)
		}
		var kept []policy.Finding
		for _, f := range fs {
			if scan.AtLeast(f.Severity, min) {
				kept = append(kept, f)
			}
		}
		if len(kept) == 0 {
			continue
		}
		total += len(kept)
		fmt.Fprintf(&b, "%s: %d finding(s) in %d deployed object(s)\n", rootName(env.Rel(d)), len(kept), len(objs))
		for _, f := range kept {
			switch f.Severity {
			case "critical":
				critical++
			case "high":
				high++
			}
			loc := ""
			if l, ok := where[f.Address]; ok {
				if l.File != "" {
					loc = " at " + l.String()
				} else {
					loc = " in " + l.String()
				}
			}
			fmt.Fprintf(&b, "  [%s] %s %s: %s%s", strings.ToUpper(f.Severity), f.ID, f.Title, f.Address, loc)
			if f.Fix != "" {
				fmt.Fprintf(&b, ". Fix: %s", oneLine(f.Fix, 200))
			}
			b.WriteString("\n")
		}
	}
	if states == 0 {
		msg := "No root module here has a state to check."
		if len(skipped) > 0 {
			msg += " Not read: " + strings.Join(skipped, "; ") + "."
		}
		return &tools.Result{Content: msg, Summary: "no state"}
	}
	head := fmt.Sprintf("What is deployed, checked against the policy pack (profile %s): %d finding(s) in %d state(s). ", profile, total, states) +
		"These are the values of the last apply; changes made outside Terraform are not in the state (a refresh-only plan shows them). " +
		"Fix them in the code (or the variable files) that set the values, then plan.\n"
	if total == 0 {
		head = fmt.Sprintf("What is deployed, checked against the policy pack (profile %s): no finding at or above %s in %d state(s).\n", profile, min, states)
	}
	out := head + "\n" + b.String()
	if len(skipped) > 0 {
		out += "\nNot read: " + strings.Join(skipped, "; ") + "."
	}
	shown, _ := textsafe.Reveal(strings.TrimSpace(out))
	return &tools.Result{Content: env.Limit(shown), Summary: fmt.Sprintf("deployed: %d finding(s) (%d critical, %d high)", total, critical, high)}
}

func (t ScanTool) policyEngine(ctx context.Context) (*policy.Engine, error) {
	if dirs := t.E.PolicyDirs(); len(dirs) > 0 {
		return policy.New(ctx, dirs)
	}
	return policy.Default(ctx)
}

func toPolicyObjects(objs []terraform.DeployedObject) []policy.StateObject {
	out := make([]policy.StateObject, 0, len(objs))
	for _, o := range objs {
		out = append(out, policy.StateObject{Address: o.Address, Type: o.Type, Name: o.Name, Values: o.Values})
	}
	return out
}

// ignoredByCode finds the block that declares each deployed object, puts
// its location into where and carries the terrafy:ignore comments above
// the block over to the object, so a finding accepted in the code is
// accepted for what is deployed too.
func ignoredByCode(ws *terraform.Workspace, rootDir string, in *policy.Input, where map[string]terraform.Location) {
	configs := map[string]map[string][]string{} // module dir -> type.name -> ignored rule ids
	for i := range in.Resources {
		r := &in.Resources[i]
		loc, ok := terraform.Locate(ws, rootDir, r.Address)
		if !ok {
			continue
		}
		where[r.Address] = loc
		if loc.File == "" {
			continue
		}
		dir := filepath.Dir(filepath.Join(ws.Root, filepath.FromSlash(loc.File)))
		ignored, seen := configs[dir]
		if !seen {
			ignored = map[string][]string{}
			if cin, err := policy.FromConfig(dir); err == nil {
				for _, cr := range cin.Resources {
					if len(cr.Ignored) > 0 {
						ignored[cr.Type+"."+cr.Name] = cr.Ignored
					}
				}
			}
			configs[dir] = ignored
		}
		r.Ignored = ignored[r.Type+"."+r.Name]
	}
}
