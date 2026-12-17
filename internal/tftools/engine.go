// Package tftools exposes the Terraform engine to the agent: specialized
// tools, checks after every file write and the quality gate.
package tftools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"encoding/json"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/scan"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// Engine is the Terraform state of one session.
type Engine struct {
	Root     string
	Home     string
	Cfg      *config.Config
	Runner   *terraform.Runner
	Schemas  *terraform.SchemaStore
	Registry *terraform.Registry

	// Target returns the deployment target (sandbox, cloud or none).
	Target func() string

	mu    sync.Mutex
	ws    *terraform.Workspace
	dirty bool
	plans map[string]*terraform.PlanResult
	// overBudget holds, by module, how its latest plan breaks the cost
	// limits; tf_apply refuses such a plan.
	overBudget map[string][]string
	// prevPlans are the plans the latest ones replaced, by module.
	prevPlans map[string]*terraform.PlanResult
	// viewed holds the latest plan to look at, offline plans too, which
	// tf_apply must never use.
	viewed map[string]*terraform.PlanResult
	// offline and prevOffline are the latest offline plans of a module
	// and the ones they replaced: they are compared with each other, not
	// with plans that read the cloud.
	offline, prevOffline map[string]*terraform.PlanResult
	// schemaFailures remembers provider sets whose schemas could not be
	// loaded, so writes do not wait on them again and again.
	schemaFailures map[string]time.Time
	// scans caches scan reports by module, scanner set and content.
	scans map[string]*scan.Report
}

// Scan runs the scanners on dir, or returns the report of an earlier scan
// with the same scanners when no file of the project changed since: the
// agent often scans again after tf_check, and the gate after both.
func (e *Engine) Scan(ctx context.Context, dir string, opts scan.Options) *scan.Report {
	run, _ := scan.Select(opts)
	names := make([]string, 0, len(run))
	for _, s := range run {
		names = append(names, s.Name())
	}
	sort.Strings(names)
	hash, ok := projectHash(e.Root)
	key := dir + "\x00" + strings.Join(names, ",") + "\x00" + e.Cfg.Policy.Profile + "\x00" + hash
	if ok {
		e.mu.Lock()
		cached := e.scans[key]
		e.mu.Unlock()
		if cached != nil {
			c := cached.Clone()
			c.Cached = true
			return c
		}
	}
	rep := scan.Run(ctx, dir, opts)
	if ok && len(rep.Errors) == 0 && ctx.Err() == nil {
		e.mu.Lock()
		if e.scans == nil || len(e.scans) > 64 {
			e.scans = map[string]*scan.Report{}
		}
		e.scans[key] = rep.Clone()
		e.mu.Unlock()
	}
	return rep
}

// RememberPlan stores the latest plan of a module for tf_apply.
func (e *Engine) RememberPlan(dir string, p *terraform.PlanResult) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.plans == nil {
		e.plans = map[string]*terraform.PlanResult{}
		e.prevPlans = map[string]*terraform.PlanResult{}
	}
	if old := e.plans[dir]; old != nil {
		e.prevPlans[dir] = old
	}
	e.plans[dir] = p
	if e.viewed == nil {
		e.viewed = map[string]*terraform.PlanResult{}
	}
	e.viewed[dir] = p
}

// RememberViewPlan stores a plan to look at that is not to be applied (an
// offline plan against the local state).
func (e *Engine) RememberViewPlan(dir string, p *terraform.PlanResult) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.viewed == nil {
		e.viewed = map[string]*terraform.PlanResult{}
	}
	e.viewed[dir] = p
	if e.offline == nil {
		e.offline, e.prevOffline = map[string]*terraform.PlanResult{}, map[string]*terraform.PlanResult{}
	}
	if old := e.offline[dir]; old != nil {
		e.prevOffline[dir] = old
	}
	e.offline[dir] = p
}

// OfflinePlans returns a module's latest offline plan and the one before.
func (e *Engine) OfflinePlans(dir string) (latest, previous *terraform.PlanResult) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.offline[dir], e.prevOffline[dir]
}

// ViewPlan returns the latest plan of a module to look at: the last
// tf_plan, offline ones included.
func (e *Engine) ViewPlan(dir string) *terraform.PlanResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.viewed[dir]
}

// rememberBudget records how a module's latest plan breaks the cost
// limits, or that it does not.
func (e *Engine) rememberBudget(dir string, over []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.overBudget == nil {
		e.overBudget = map[string][]string{}
	}
	e.overBudget[dir] = over
}

// OverBudget says how a module's latest plan breaks the cost limits.
func (e *Engine) OverBudget(dir string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.overBudget[dir]
}

// PreviousPlan returns the plan of a module before its latest one.
func (e *Engine) PreviousPlan(dir string) *terraform.PlanResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.prevPlans[dir]
}

// LastPlan returns the latest plan of a module.
func (e *Engine) LastPlan(dir string) *terraform.PlanResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.plans[dir]
}

func (e *Engine) target() string {
	if e.Target == nil {
		return "sandbox"
	}
	return e.Target()
}

// NewEngine creates the engine. bin may be nil when Terraform is missing.
func NewEngine(root, home string, cfg *config.Config, bin *terraform.Binary) *Engine {
	timeout, _ := time.ParseDuration(cfg.Terraform.Timeout)
	cacheDir := cfg.Terraform.PluginCacheDir
	if cacheDir == "" && os.Getenv("TF_PLUGIN_CACHE_DIR") == "" {
		cacheDir = filepath.Join(home, "cache", "plugins")
	}
	r := &terraform.Runner{Bin: bin, PluginCacheDir: cacheDir, Timeout: timeout}
	return &Engine{
		Root:     root,
		Home:     home,
		Cfg:      cfg,
		Runner:   r,
		Schemas:  terraform.NewSchemaStore(r, filepath.Join(home, "cache", "schemas")),
		Registry: terraform.NewRegistry(filepath.Join(home, "cache"), tools.UserAgent()),
		dirty:    true,
	}
}

// Workspace returns the indexed workspace, rescanning after changes.
func (e *Engine) Workspace() *terraform.Workspace {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ws == nil || e.dirty {
		ws, err := terraform.Scan(e.Root)
		if err != nil {
			ws = &terraform.Workspace{Root: e.Root}
		}
		e.ws, e.dirty = ws, false
	}
	return e.ws
}

// Invalidate marks the workspace index stale.
func (e *Engine) Invalidate() {
	e.mu.Lock()
	e.dirty = true
	e.mu.Unlock()
}

// ErrNoTerraform explains a missing binary to the model.
var ErrNoTerraform = errors.New("terraform (or tofu) is not installed, so this cannot run; say so to the user")

// ModuleDir resolves a directory argument to a module with .tf files.
func (e *Engine) ModuleDir(env *tools.Env, dir string) (string, *terraform.Module, error) {
	abs, _ := env.Resolve(dir)
	st, err := os.Stat(abs)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %v", env.Rel(abs), err)
	}
	if !st.IsDir() {
		abs = filepath.Dir(abs)
	}
	m := e.Workspace().Find(abs)
	if m == nil {
		mm, err := terraform.ScanModule(abs)
		if err != nil || len(mm.Files) == 0 {
			return "", nil, fmt.Errorf("%s contains no .tf files; pass the directory of a Terraform module (use tf_map to find them)", env.Rel(abs))
		}
		m = mm
	}
	return abs, m, nil
}

// PolicyDirs returns the directories with custom Rego policies:
// ~/.terrafy/policies when it exists, then [policy] dirs (relative paths
// are relative to the project root).
func (e *Engine) PolicyDirs() []string {
	var dirs []string
	if fi, err := os.Stat(filepath.Join(e.Home, "policies")); err == nil && fi.IsDir() {
		dirs = append(dirs, filepath.Join(e.Home, "policies"))
	}
	for _, d := range e.Cfg.Policy.Dirs {
		if strings.HasPrefix(d, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				d = filepath.Join(home, d[2:])
			}
		}
		if !filepath.IsAbs(d) {
			d = filepath.Join(e.Root, d)
		}
		dirs = append(dirs, d)
	}
	return dirs
}

// ScanEnv returns scanner settings.
func (e *Engine) ScanEnv() scan.Env {
	timeout, _ := time.ParseDuration(e.Cfg.Scanners.Timeout)
	env := scan.Env{CacheDir: filepath.Join(e.Home, "cache"), Timeout: timeout, PolicyProfile: e.Cfg.Policy.Profile,
		IAMActions: e.Cfg.Policy.IAMActions != "off"}
	env.PolicyDirs = e.PolicyDirs()
	return env
}

// ScanOptions returns the configured scanner selection.
func (e *Engine) ScanOptions(only []string) scan.Options {
	return scan.Options{Only: only, Enabled: e.Cfg.Scanners.Enabled, Disabled: e.Cfg.Scanners.Disabled, Env: e.ScanEnv()}
}

// SchemasFor returns schemas of a module from the cache, loading them from
// an initialized module when possible (no downloads).
func (e *Engine) SchemasFor(ctx context.Context, m *terraform.Module) map[string]terraform.Loaded {
	loaded := e.Schemas.Cached(m)
	if len(loaded) > 0 || e.Runner.Bin == nil {
		return loaded
	}
	if m.Initialized {
		if l, err := e.Schemas.Load(ctx, m, false, nil); err == nil && len(l) > 0 {
			return l
		}
	}
	// Just-in-time grounding: load the schemas in a scratch directory once
	// per provider version, so every write is checked without the model
	// asking for schemas first. Failures (offline, private registries) are
	// remembered for a while instead of slowing down every write.
	key := strings.Join(m.ProviderSources(), ",")
	if key == "" {
		return loaded
	}
	e.mu.Lock()
	failedAt, failed := e.schemaFailures[key]
	e.mu.Unlock()
	if failed && time.Since(failedAt) < 10*time.Minute {
		return loaded
	}
	lctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	l, err := e.Schemas.Load(lctx, m, true, nil)
	if err != nil || len(l) == 0 {
		e.mu.Lock()
		if e.schemaFailures == nil {
			e.schemaFailures = map[string]time.Time{}
		}
		e.schemaFailures[key] = time.Now()
		e.mu.Unlock()
		return loaded
	}
	return l
}

func isTerraformFile(path string) bool {
	return strings.HasSuffix(path, ".tf") || strings.HasSuffix(path, ".tftest.hcl") || strings.HasSuffix(path, ".tfvars") || strings.HasSuffix(path, ".tfquery.hcl")
}

func rel(env *tools.Env, abs string) string { return env.Rel(abs) }

// stateSeenFile keeps the highest serial Terrafy saw per state lineage, so
// a state that went back in time is noticed across sessions.
func (e *Engine) stateSeenFile() string { return filepath.Join(e.Home, "state-serials.json") }

var stateSeenMu sync.Mutex

func (e *Engine) loadStateSeen() map[string]int {
	seen := map[string]int{}
	if data, err := os.ReadFile(e.stateSeenFile()); err == nil {
		_ = json.Unmarshal(data, &seen)
	}
	return seen
}

// StateWarnings checks the local state of dir (not with a remote backend:
// a terraform.tfstate next to it is stale then) for an older copy or one
// from another history.
func (e *Engine) StateWarnings(dir string) []string {
	if remoteBackend(dir) {
		return nil
	}
	stateSeenMu.Lock()
	seen := e.loadStateSeen()
	stateSeenMu.Unlock()
	_, warnings, _ := terraform.CheckState(dir, seen)
	return warnings
}

// RecordState remembers the serial of dir's local state after a plan or an
// apply.
func (e *Engine) RecordState(dir string) {
	if e.Home == "" || remoteBackend(dir) {
		return
	}
	id, err := terraform.ReadStateIdentity(filepath.Join(dir, "terraform.tfstate"))
	if err != nil {
		return
	}
	stateSeenMu.Lock()
	defer stateSeenMu.Unlock()
	seen := e.loadStateSeen()
	if seen[id.Lineage] >= id.Serial {
		return
	}
	seen[id.Lineage] = id.Serial
	if data, err := json.Marshal(seen); err == nil {
		_ = os.MkdirAll(e.Home, 0o700)
		_ = os.WriteFile(e.stateSeenFile(), data, 0o600)
	}
}
