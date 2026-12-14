package tftools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terra/internal/sandbox"
	"github.com/SomnaiseResearch/terra/internal/terraform"
)

// deployOutcome is the cached result of the deploy stage for one module
// and one content hash.
type deployOutcome struct {
	status   string // pass, fail, note or skip
	detail   string
	passed   string
	findings []gateFinding
}

// deployStage applies a root module in the local AWS sandbox and destroys
// it again. It runs last, only when every other stage passed, and never for
// configurations that run local programs: those need the user's approval
// through sandbox_apply.
func (g *Gate) deployStage(ctx context.Context, dir string, m *terraform.Module, block bool, stage func(name, status, detail string)) deployOutcome {
	skip := func(reason string) deployOutcome {
		return deployOutcome{status: "skip", detail: reason}
	}
	if g.E.target() == "none" {
		return skip("the deployment target is none")
	}
	if g.E.Runner.Bin == nil {
		return skip("terraform not found")
	}
	if g.isChildModule(dir) {
		return skip("child module: deployed through its callers")
	}
	if len(m.Resources) == 0 && len(m.ModuleCalls) == 0 {
		return skip("no resources")
	}
	if other := nonAWSProviders(m); len(other) > 0 {
		return skip("the sandbox emulates AWS only (" + strings.Join(other, ", ") + ")")
	}
	if missing := requiredWithoutValues(dir, m); len(missing) > 0 {
		return skip("required variables without values: " + strings.Join(missing, ", "))
	}
	for _, c := range terraform.ExecConstructs(dir) {
		if c.Phase == "apply" || c.Phase == "plan" {
			return skip("the configuration runs local programs (" + c.String() + "); deploy it with sandbox_apply, which asks first")
		}
	}
	if !sandbox.DockerAvailable(ctx) {
		return skip("Docker is not running")
	}

	hash, hashed := projectHash(g.Env.Root)
	key := dir + "\x00" + hash
	if hashed {
		g.mu.Lock()
		cached, ok := g.deployed[key]
		g.mu.Unlock()
		if ok {
			cached.detail = strings.TrimSpace(cached.detail + " (unchanged since the last deployment)")
			return cached
		}
	}

	timeout := 5 * time.Minute
	if d, err := time.ParseDuration(g.E.Cfg.Gate.DeployTimeout); err == nil && d > 0 {
		timeout = d
	}
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stage("deploy", "running", "sandbox apply and destroy")
	res, eng, _, err := g.E.sandboxDeploy(dctx, g.Env.Root, dir, "", sandbox.ApplyOptions{}, nil)
	var out deployOutcome
	switch {
	case err != nil:
		return skip("sandbox unavailable: " + oneLine(err.Error(), 100))
	case ctx.Err() != nil:
		return skip("interrupted")
	case res.Applied:
		out = deployOutcome{status: "pass", detail: fmt.Sprintf("%d resources on %s", len(res.Resources), eng.Name),
			passed: fmt.Sprintf("deploy (%d resources applied and destroyed in the %s sandbox)", len(res.Resources), eng.Name)}
		if !res.Destroyed {
			out.passed = fmt.Sprintf("deploy (%d resources applied in the %s sandbox)", len(res.Resources), eng.Name)
			out.findings = append(out.findings, gateFinding{false, "deploy: the sandbox could not destroy every resource; they stay in the emulator until it restarts (terrafy sandbox stop)."})
		}
		if res.CopyDir != "" && res.Destroyed {
			_ = os.RemoveAll(res.CopyDir)
		}
	case len(res.KnownIssues) > 0:
		out = deployOutcome{status: "note", detail: "emulator gap on " + eng.Name}
		out.findings = append(out.findings, gateFinding{false, "deploy: the " + eng.Name + " sandbox does not support part of this configuration (" +
			oneLine(strings.Join(res.KnownIssues, " "), 200) + "). This says nothing about AWS; do not change code for it."})
	case dctx.Err() != nil:
		return skip(fmt.Sprintf("the sandbox deployment took longer than %s", timeout))
	default:
		out = deployOutcome{status: "fail", detail: "apply failed on " + eng.Name}
		errs := applyErrors(res.ApplyLog)
		if len(errs) == 0 {
			errs = []string{oneLine(res.Error, 300)}
		}
		for _, e := range errs {
			text := "deploy (" + eng.Name + " sandbox): " + e
			if !block {
				text += " (an AWS emulator: check whether AWS would reject this too before changing code)"
			}
			out.findings = append(out.findings, gateFinding{block, text})
		}
	}
	if hashed {
		g.mu.Lock()
		if g.deployed == nil {
			g.deployed = map[string]deployOutcome{}
		}
		g.deployed[key] = out
		g.mu.Unlock()
	}
	return out
}

// isChildModule reports whether another module of the workspace calls dir.
func (g *Gate) isChildModule(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	for _, wm := range g.E.Workspace().Modules {
		if wm.Dir == abs && len(wm.UsedBy) > 0 {
			return true
		}
	}
	return false
}

// requiredWithoutValues lists variables without a default when no tfvars
// file next to the module could set them.
func requiredWithoutValues(dir string, m *terraform.Module) []string {
	var missing []string
	for _, v := range m.Variables {
		if !v.HasDefault {
			missing = append(missing, v.Name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := e.Name()
		if n == "terraform.tfvars" || n == "terraform.tfvars.json" || strings.HasSuffix(n, ".auto.tfvars") || strings.HasSuffix(n, ".auto.tfvars.json") {
			return nil // values may come from there; apply reports what is still missing
		}
	}
	sort.Strings(missing)
	return missing
}

// projectHash hashes the files a sandbox deployment copies. It gives up on
// very large projects, which are then deployed every time.
func projectHash(root string) (string, bool) {
	const limit = 64 << 20
	h := sha256.New()
	total := int64(0)
	ok := true
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !ok {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (name == ".terraform" || name == ".git" || name == ".terrafy" || name == "node_modules" || name == ".terragrunt-cache") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.Contains(name, ".tfstate") || strings.HasSuffix(name, ".tfplan") || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		total += info.Size()
		if total > limit {
			ok = false
			return filepath.SkipAll
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		rel, _ := filepath.Rel(root, path)
		fmt.Fprintf(h, "%s\x00%d\x00", rel, info.Size())
		_, _ = io.Copy(h, f)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), ok
}

var (
	applyErrorRE = regexp.MustCompile(`(?m)^(?:│\s*)?Error: (.+)$`)
	applyWithRE  = regexp.MustCompile(`(?m)^(?:│\s*)?\s*with ([^,\s]+),`)
)

// applyErrors extracts "address: message" pairs from a terraform apply log.
func applyErrors(log string) []string {
	var out []string
	locs := applyErrorRE.FindAllStringSubmatchIndex(log, -1)
	for i, loc := range locs {
		msg := strings.TrimSpace(log[loc[2]:loc[3]])
		end := len(log)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		if w := applyWithRE.FindStringSubmatch(log[loc[1]:end]); w != nil {
			msg = w[1] + ": " + msg
		}
		out = append(out, oneLine(msg, 300))
		if len(out) == 5 {
			break
		}
	}
	return out
}
