package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
)

// Layer describes one configuration source that was considered.
type Layer struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Loaded  bool   `json:"loaded"`
	Trusted bool   `json:"trusted"`
	// Dropped lists keys ignored because the project is not trusted.
	Dropped []string `json:"dropped,omitempty"`
}

// Result is a loaded configuration together with its provenance.
type Result struct {
	Config      *Config
	Layers      []Layer
	HomeDir     string
	ProjectRoot string
	// UntrustedKeys is non-empty when the project config asked for settings
	// that only apply after the user trusts the project.
	UntrustedKeys []string
}

// Options controls loading.
type Options struct {
	// Cwd is the working directory; empty means os.Getwd.
	Cwd string
	// TrustProject forces the project layers to be trusted.
	TrustProject bool
	// SkipUser ignores the user file (used by tests).
	SkipUser bool
}

// untrustedAllowed lists top-level keys a project file may set before the
// user trusts the project. Everything else can execute code or redirect
// credentials (hooks, MCP servers, provider URLs, binaries, allow rules).
var untrustedAllowed = map[string]bool{
	"model":             true,
	"small_model":       true,
	"goal_model":        true,
	"effort":            true,
	"max_turns":         true,
	"max_output_tokens": true,
	"models":            true,
	"gate":              true,
	"scanners":          true,
	"ui":                true,
	"context":           true,
	"cloud":             true, // filtered further: may only disable clouds
	"permissions":       true, // filtered further: only stricter rules survive
	"policy":            true, // filtered further: no custom policy directories
	"target":            true, // filtered further: may not unlock real clouds
	"terraform":         true, // filtered further: no binary override
	"cost":              true, // filtered further: may only turn Infracost off
}

// appendKeys are list settings that accumulate across layers instead of
// being replaced.
var appendKeys = map[string]bool{
	"permissions.allow":           true,
	"permissions.ask":             true,
	"permissions.deny":            true,
	"permissions.protected_paths": true,
}

// HomeDir returns the per-user state directory, always as an absolute
// path: Terraform runs in other directories and writes plans below it.
func HomeDir() string {
	if v := os.Getenv(brand.EnvVar("HOME")); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), brand.HomeDirName)
	}
	return filepath.Join(home, brand.HomeDirName)
}

// ProjectRoot walks up from dir to the nearest directory that contains a
// project config directory or a .git entry. It returns dir when none exists.
func ProjectRoot(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	home, _ := os.UserHomeDir()
	for cur := abs; ; {
		if cur != home {
			if st, err := os.Stat(filepath.Join(cur, brand.ProjectDirName)); err == nil && st.IsDir() {
				return cur
			}
		}
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		cur = parent
	}
}

// Load reads and merges every configuration layer.
func Load(opts Options) (*Result, error) {
	cwd := opts.Cwd
	if cwd == "" {
		var err error
		if cwd, err = os.Getwd(); err != nil {
			return nil, err
		}
	}
	res := &Result{
		HomeDir:     HomeDir(),
		ProjectRoot: ProjectRoot(cwd),
	}
	trusted := opts.TrustProject || IsTrusted(res.HomeDir, res.ProjectRoot)

	merged := map[string]any{}
	var lists = map[string][]string{}

	addLayer := func(name, path string, isProject bool) error {
		layer := Layer{Name: name, Path: path, Trusted: !isProject || trusted}
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			res.Layers = append(res.Layers, layer)
			return nil
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		var m map[string]any
		if err := toml.Unmarshal(data, &m); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		canonicalKeys(m, configType)
		if isProject && !trusted {
			layer.Dropped = append(filterUntrusted(m), tightenOnly(merged, m)...)
			res.UntrustedKeys = append(res.UntrustedKeys, layer.Dropped...)
		}
		collectLists(m, "", lists)
		deepMerge(merged, m, "")
		layer.Loaded = true
		res.Layers = append(res.Layers, layer)
		return nil
	}

	if !opts.SkipUser {
		if err := addLayer("user", filepath.Join(res.HomeDir, "config.toml"), false); err != nil {
			return nil, err
		}
	}
	projDir := filepath.Join(res.ProjectRoot, brand.ProjectDirName)
	if projDir != res.HomeDir {
		if err := addLayer("project", filepath.Join(projDir, "config.toml"), true); err != nil {
			return nil, err
		}
		if err := addLayer("local", filepath.Join(projDir, "config.local.toml"), true); err != nil {
			return nil, err
		}
	}

	cfg := Defaults()
	if len(merged) > 0 {
		data, err := toml.Marshal(merged)
		if err != nil {
			return nil, err
		}
		if err := toml.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("decode config: %w", err)
		}
	}
	// Accumulating lists: defaults first, then every layer in order.
	base := Defaults()
	cfg.Permissions.Allow = dedupe(lists["permissions.allow"])
	cfg.Permissions.Ask = dedupe(lists["permissions.ask"])
	cfg.Permissions.Deny = dedupe(lists["permissions.deny"])
	cfg.Permissions.ProtectedPaths = dedupe(append(base.Permissions.ProtectedPaths, lists["permissions.protected_paths"]...))

	applyEnv(cfg)
	cfg.StoredKeys = APIKeys(res.HomeDir)
	// The credentials file is protected wherever the home directory is.
	cfg.Permissions.ProtectedPaths = dedupe(append(cfg.Permissions.ProtectedPaths, CredentialsPath(res.HomeDir)))
	// The legacy switch maps onto the target.
	if cfg.Permissions.AllowApply && cfg.Target == "sandbox" {
		cfg.Target = "cloud"
	}
	res.Config = cfg
	return res, nil
}

// budgetKeys are the cost limits; an untrusted project may only lower them.
var budgetKeys = []string{"max_monthly_increase", "max_monthly_total"}

func limitValue(v any) float64 {
	switch n := v.(type) {
	case int64:
		return float64(n)
	case float64:
		return n
	}
	return 0
}

// tightenOnly drops the budgets of an untrusted layer that are higher
// than the trusted ones already merged, and returns their names.
func tightenOnly(merged, m map[string]any) []string {
	c, ok := m["cost"].(map[string]any)
	if !ok {
		return nil
	}
	prev, _ := merged["cost"].(map[string]any)
	var dropped []string
	for _, k := range budgetKeys {
		v, ok := c[k]
		if !ok || prev == nil {
			continue
		}
		if old := limitValue(prev[k]); old > 0 && limitValue(v) > old {
			dropped = append(dropped, "cost."+k)
			delete(c, k)
		}
	}
	return dropped
}

// filterUntrusted removes settings an untrusted project may not set and
// returns the dotted names of what was removed.
func filterUntrusted(m map[string]any) []string {
	var dropped []string
	for k := range m {
		if !untrustedAllowed[k] {
			dropped = append(dropped, k)
			delete(m, k)
		}
	}
	if p, ok := m["permissions"].(map[string]any); ok {
		for _, k := range []string{"allow", "allow_apply", "mode", "protected_paths", "shell_sandbox", "terraform_guard"} {
			if _, ok := p[k]; ok {
				// An untrusted project may only make the agent stricter.
				if k == "mode" && p[k] == "plan" {
					continue
				}
				dropped = append(dropped, "permissions."+k)
				delete(p, k)
			}
		}
	}
	if p, ok := m["policy"].(map[string]any); ok {
		if _, ok := p["dirs"]; ok {
			dropped = append(dropped, "policy.dirs")
			delete(p, "dirs")
		}
		if p["profile"] == "off" {
			dropped = append(dropped, "policy.profile")
			delete(p, "profile")
		}
		if p["iam_actions"] == "off" {
			dropped = append(dropped, "policy.iam_actions")
			delete(p, "iam_actions")
		}
	}
	// Infracost sends resource data to its pricing API: a project may turn
	// it off, not on.
	if c, ok := m["cost"].(map[string]any); ok {
		if v, ok := c["infracost"]; ok && v != "off" {
			dropped = append(dropped, "cost.infracost")
			delete(c, "infracost")
		}
		// A budget may be set, never lifted: zero means no limit.
		for _, k := range budgetKeys {
			if v, ok := c[k]; ok && limitValue(v) <= 0 {
				dropped = append(dropped, "cost."+k)
				delete(c, k)
			}
		}
	}
	// Checks may be tightened by an untrusted project, never switched off.
	if g, ok := m["gate"].(map[string]any); ok {
		for _, k := range []string{"enabled", "validate", "lint", "security"} {
			if v, ok := g[k]; ok && v != true {
				dropped = append(dropped, "gate."+k)
				delete(g, k)
			}
		}
		if v, ok := g["fail_on"].(string); ok && v != "high" && v != "medium" && v != "low" {
			dropped = append(dropped, "gate.fail_on")
			delete(g, "fail_on")
		}
		if v, ok := g["max_rounds"].(int64); ok && v < 1 {
			dropped = append(dropped, "gate.max_rounds")
			delete(g, "max_rounds")
		}
		if v, ok := g["mock_plan"]; ok && v != "block" {
			dropped = append(dropped, "gate.mock_plan")
			delete(g, "mock_plan")
		}
		// Deploying runs terraform apply and Docker: only trusted config.
		for _, k := range []string{"scanners", "scan_timeout", "deploy", "deploy_timeout"} {
			if _, ok := g[k]; ok {
				dropped = append(dropped, "gate."+k)
				delete(g, k)
			}
		}
	}
	if sc, ok := m["scanners"].(map[string]any); ok {
		if _, ok := sc["disabled"]; ok {
			dropped = append(dropped, "scanners.disabled")
			delete(sc, "disabled")
		}
	}
	if c, ok := m["cloud"].(map[string]any); ok {
		// Profiles, subscriptions and projects pick credentials and
		// accounts; an untrusted project may only turn cloud context off.
		for name, v := range c {
			sec, ok := v.(map[string]any)
			if !ok {
				dropped = append(dropped, "cloud."+name)
				delete(c, name)
				continue
			}
			for k, val := range sec {
				if k == "enabled" && val == false {
					continue
				}
				dropped = append(dropped, "cloud."+name+"."+k)
				delete(sec, k)
			}
		}
	}
	if v, ok := m["target"].(string); ok && v == "cloud" {
		dropped = append(dropped, "target")
		delete(m, "target")
	}
	if t, ok := m["terraform"].(map[string]any); ok {
		for _, k := range []string{"binary", "plugin_cache_dir"} {
			if _, ok := t[k]; ok {
				dropped = append(dropped, "terraform."+k)
				delete(t, k)
			}
		}
	}
	slices.Sort(dropped)
	return dropped
}

var configType = reflect.TypeFor[Config]()

// canonicalKeys renames every key that names a field of t to the field's
// own name. The decoder matches keys to fields case-insensitively (it
// compares strings.ToLower of both), so "Binary" sets terraform.binary;
// the untrusted filter and the list handling compare exact names and must
// see the keys as the decoder will. Map keys (provider, hook and server
// names) are left alone. When two keys name the same field, the exact one
// wins.
func canonicalKeys(m map[string]any, t reflect.Type) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Map:
		for _, v := range m {
			canonicalValue(v, t.Elem())
		}
	case reflect.Struct:
		fields := tomlFields(t)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			f, ok := fields[strings.ToLower(k)]
			if !ok {
				continue
			}
			v := m[k]
			if k != f.name {
				delete(m, k)
				if _, exact := m[f.name]; exact {
					continue
				}
				m[f.name] = v
			}
		}
		for _, f := range fields {
			if v, ok := m[f.name]; ok {
				canonicalValue(v, f.typ)
			}
		}
	}
}

func canonicalValue(v any, t reflect.Type) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch x := v.(type) {
	case map[string]any:
		canonicalKeys(x, t)
	case []any:
		if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
			for _, e := range x {
				canonicalValue(e, t.Elem())
			}
		}
	}
}

type tomlField struct {
	name string
	typ  reflect.Type
}

// tomlFields maps the lowercased key of every field of t to the field, the
// way the decoder names them: the toml tag, or the Go name without one.
func tomlFields(t reflect.Type) map[string]tomlField {
	out := map[string]tomlField{}
	for f := range t.Fields() {
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("toml"), ",")
		if name == "-" {
			continue
		}
		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				for k, v := range tomlFields(ft) {
					if _, ok := out[k]; !ok {
						out[k] = v
					}
				}
				continue
			}
		}
		if name == "" {
			name = f.Name
		}
		if _, ok := out[strings.ToLower(name)]; !ok {
			out[strings.ToLower(name)] = tomlField{name: name, typ: f.Type}
		}
	}
	return out
}

// collectLists records accumulating list values of one layer.
func collectLists(m map[string]any, prefix string, out map[string][]string) {
	for k, v := range m {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		if sub, ok := v.(map[string]any); ok {
			collectLists(sub, key, out)
			continue
		}
		if !appendKeys[key] {
			continue
		}
		if arr, ok := v.([]any); ok {
			for _, item := range arr {
				if s, ok := item.(string); ok {
					out[key] = append(out[key], s)
				}
			}
		}
	}
}

// deepMerge merges src into dst. Maps merge recursively, hook lists append,
// everything else is replaced by the later layer.
func deepMerge(dst, src map[string]any, prefix string) {
	for k, v := range src {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		if sv, ok := v.(map[string]any); ok {
			if dv, ok := dst[k].(map[string]any); ok {
				deepMerge(dv, sv, key)
				continue
			}
			cp := map[string]any{}
			deepMerge(cp, sv, key)
			dst[k] = cp
			continue
		}
		if strings.HasPrefix(key, "hooks.") {
			if dv, ok := dst[k].([]any); ok {
				if sv, ok := v.([]any); ok {
					dst[k] = append(slices.Clone(dv), sv...)
					continue
				}
			}
		}
		dst[k] = v
	}
}

func applyEnv(cfg *Config) {
	if v := os.Getenv(brand.EnvVar("MODEL")); v != "" {
		cfg.Model = v
	}
	if v := os.Getenv(brand.EnvVar("SMALL_MODEL")); v != "" {
		cfg.SmallModel = v
	}
	if v := os.Getenv(brand.EnvVar("GOAL_MODEL")); v != "" {
		cfg.GoalModel = v
	}
	if v := os.Getenv(brand.EnvVar("EFFORT")); v != "" {
		cfg.Effort = v
	}
	if v := os.Getenv(brand.EnvVar("MODE")); v != "" {
		cfg.Permissions.Mode = v
	}
	if v := os.Getenv(brand.EnvVar("THEME")); v != "" {
		cfg.UI.Theme = v
	}
	if v := os.Getenv(brand.EnvVar("TARGET")); v != "" {
		cfg.Target = v
	}
	if v := os.Getenv(brand.EnvVar("TERRAFORM_BINARY")); v != "" {
		cfg.Terraform.Binary = v
	}
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
