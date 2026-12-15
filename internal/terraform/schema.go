package terraform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	goversion "github.com/hashicorp/go-version"
	tfjson "github.com/hashicorp/terraform-json"
)

// SchemaStore loads provider schemas and caches them per provider version.
// Schemas come from `terraform providers schema -json`, so they always match
// the exact provider version a module uses.
type SchemaStore struct {
	Runner   *Runner
	CacheDir string

	mu  sync.Mutex
	mem map[string]*tfjson.ProviderSchema // "registry.terraform.io/hashicorp/aws@6.75.0"
	// latest maps a provider address to the newest version loaded, used when
	// a module has no lock file.
	latest map[string]string
}

// NewSchemaStore creates a store.
func NewSchemaStore(r *Runner, cacheDir string) *SchemaStore {
	return &SchemaStore{Runner: r, CacheDir: cacheDir, mem: map[string]*tfjson.ProviderSchema{}, latest: map[string]string{}}
}

// FullAddress expands "hashicorp/aws" to "registry.terraform.io/hashicorp/aws".
func FullAddress(source string) string {
	source = strings.ToLower(strings.TrimSpace(source))
	parts := strings.Split(source, "/")
	switch len(parts) {
	case 1:
		return "registry.terraform.io/hashicorp/" + parts[0]
	case 2:
		return "registry.terraform.io/" + source
	}
	return source
}

// IsBuiltinProvider reports whether a provider is built into the binary
// (terraform.io/builtin/terraform): nothing installs it, the lock file
// does not list it, and its version is the binary's.
func IsBuiltinProvider(source string) bool {
	return strings.HasPrefix(FullAddress(source), "terraform.io/builtin/")
}

// builtinVersion is the version the schemas of built-in providers are kept
// under: the binary's name and version, since they change with it.
func (s *SchemaStore) builtinVersion() string {
	if s.Runner == nil || s.Runner.Bin == nil {
		return ""
	}
	return s.Runner.Bin.Name + "-" + s.Runner.Bin.Version
}

func (s *SchemaStore) path(addr, version string) string {
	return filepath.Join(s.CacheDir, filepath.FromSlash(addr), version+".json")
}

// Loaded is a provider schema with its identity.
type Loaded struct {
	Address string
	Version string
	Schema  *tfjson.ProviderSchema
}

func (s *SchemaStore) get(addr, version string) *tfjson.ProviderSchema {
	key := addr + "@" + version
	s.mu.Lock()
	if ps, ok := s.mem[key]; ok {
		s.mu.Unlock()
		return ps
	}
	s.mu.Unlock()
	data, err := os.ReadFile(s.path(addr, version))
	if err != nil {
		return nil
	}
	var ps tfjson.ProviderSchema
	if json.Unmarshal(data, &ps) != nil {
		return nil
	}
	s.put(addr, version, &ps, false)
	return &ps
}

func (s *SchemaStore) put(addr, version string, ps *tfjson.ProviderSchema, persist bool) {
	s.mu.Lock()
	s.mem[addr+"@"+version] = ps
	if cur, ok := s.latest[addr]; !ok || compareVersions(version, cur) > 0 {
		s.latest[addr] = version
	}
	s.mu.Unlock()
	if !persist {
		return
	}
	p := s.path(addr, version)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	data, err := json.Marshal(ps)
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, data, 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
}

// Cached returns schemas for a module without running Terraform: from the
// lock file versions, or, without a lock, the newest cached version that
// meets the module's version constraint (a 6.x schema would call 5.x
// arguments unsupported).
func (s *SchemaStore) Cached(m *Module) map[string]Loaded {
	out := map[string]Loaded{}
	for _, addr := range moduleProviders(m) {
		version := ""
		if IsBuiltinProvider(addr) {
			version = s.builtinVersion()
		}
		for la, v := range m.Locked {
			if strings.EqualFold(la, addr) {
				version = v
			}
		}
		if version == "" {
			version = s.newestCached(addr, constraintFor(m, addr))
		}
		if version == "" {
			continue
		}
		if ps := s.get(addr, version); ps != nil {
			out[addr] = Loaded{Address: addr, Version: version, Schema: ps}
		}
	}
	return out
}

// constraintFor returns the version constraint a module sets for a
// provider address, or "".
func constraintFor(m *Module, addr string) string {
	for _, req := range m.RequiredProviders {
		if FullAddress(req.Source) == addr {
			return req.Version
		}
	}
	return ""
}

// meets reports whether version satisfies constraint; an empty or
// unparsable constraint is met by any version.
func meets(version, constraint string) bool {
	if strings.TrimSpace(constraint) == "" {
		return true
	}
	c, err := goversion.NewConstraint(constraint)
	if err != nil {
		return true
	}
	v, err := goversion.NewVersion(version)
	return err == nil && c.Check(v)
}

func (s *SchemaStore) newestCached(addr, constraint string) string {
	s.mu.Lock()
	v := s.latest[addr]
	s.mu.Unlock()
	if v != "" && meets(v, constraint) {
		return v
	}
	entries, err := os.ReadDir(filepath.Join(s.CacheDir, filepath.FromSlash(addr)))
	if err != nil {
		return ""
	}
	var versions []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			versions = append(versions, strings.TrimSuffix(e.Name(), ".json"))
		}
	}
	sort.Slice(versions, func(i, j int) bool { return compareVersions(versions[i], versions[j]) > 0 })
	for _, v := range versions {
		if meets(v, constraint) {
			return v
		}
	}
	return ""
}

// moduleProviders lists the provider addresses a module needs.
func moduleProviders(m *Module) []string {
	seen := map[string]bool{}
	var out []string
	add := func(source string) {
		a := FullAddress(source)
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	for _, req := range m.RequiredProviders {
		add(req.Source)
	}
	for _, list := range [][]Block{m.Resources, m.DataSources, m.Ephemeral} {
		for _, b := range list {
			_, src := m.ProviderFor(b.Type, b.Provider)
			add(src)
		}
	}
	sort.Strings(out)
	return out
}

// ProviderSources lists the full provider addresses a module needs.
func (m *Module) ProviderSources() []string { return moduleProviders(m) }

// Load returns the schemas of a module's providers. It reads the cache,
// then the module's own initialized providers, and, when download is true,
// initializes a scratch directory that mirrors the module's
// required_providers (never touching the user's .terraform directory).
func (s *SchemaStore) Load(ctx context.Context, m *Module, download bool, onOutput func(string)) (map[string]Loaded, error) {
	want := moduleProviders(m)
	have := s.Cached(m)
	if len(have) == len(want) && len(want) > 0 {
		return have, nil
	}
	if m.Initialized && len(m.Locked) > 0 {
		if err := s.loadFrom(ctx, m.Dir, m.Locked); err == nil {
			have = s.Cached(m)
			if len(have) == len(want) {
				return have, nil
			}
		}
	}
	if !download {
		if len(have) == 0 {
			return have, errors.New("provider schemas are not cached yet; call tf_schema to download them")
		}
		return have, nil
	}
	work, locked, err := s.scratchInit(ctx, m, want, onOutput)
	if err != nil {
		return have, err
	}
	if err := s.loadFrom(ctx, work, locked); err != nil {
		return have, err
	}
	// Without a lock file, remember the versions just resolved.
	for addr, v := range locked {
		s.mu.Lock()
		s.latest[strings.ToLower(addr)] = v
		s.mu.Unlock()
	}
	return s.Cached(m), nil
}

// LoadProvider loads one provider (latest matching constraint) in a scratch dir.
func (s *SchemaStore) LoadProvider(ctx context.Context, source, constraint string, onOutput func(string)) (Loaded, error) {
	addr := FullAddress(source)
	version := ""
	if IsBuiltinProvider(addr) {
		// Built into the binary: a schema read once is good until the
		// binary changes.
		if version = s.builtinVersion(); version != "" {
			if ps := s.get(addr, version); ps != nil {
				return Loaded{Address: addr, Version: version, Schema: ps}, nil
			}
		}
	}
	m := &Module{RequiredProviders: map[string]ProviderReq{"p": {Source: source, Version: constraint}}}
	work, locked, err := s.scratchInit(ctx, m, []string{addr}, onOutput)
	if err != nil {
		return Loaded{}, err
	}
	if err := s.loadFrom(ctx, work, locked); err != nil {
		return Loaded{}, err
	}
	for la, v := range locked {
		if strings.EqualFold(la, addr) {
			version = v
		}
	}
	if version != "" {
		if ps := s.get(addr, version); ps != nil {
			return Loaded{Address: addr, Version: version, Schema: ps}, nil
		}
	}
	return Loaded{}, fmt.Errorf("schema for %s not found after init", addr)
}

func (s *SchemaStore) loadFrom(ctx context.Context, dir string, locked map[string]string) error {
	out, err := s.Runner.Run(ctx, dir, []string{"providers", "schema", "-json"}, RunOptions{})
	if err != nil {
		return err
	}
	if out.ExitCode != 0 {
		return out.Err()
	}
	var all tfjson.ProviderSchemas
	if err := json.Unmarshal([]byte(out.Stdout), &all); err != nil {
		return fmt.Errorf("parse provider schemas: %w", err)
	}
	for addr, ps := range all.Schemas {
		version := ""
		if IsBuiltinProvider(addr) {
			version = s.builtinVersion()
		}
		for la, v := range locked {
			if strings.EqualFold(la, addr) {
				version = v
			}
		}
		if version == "" {
			continue
		}
		s.put(strings.ToLower(addr), version, ps, true)
	}
	return nil
}

// scratchInit creates (or reuses) a directory with only a terraform block
// and runs init there. It returns the directory and the resolved versions.
func (s *SchemaStore) scratchInit(ctx context.Context, m *Module, want []string, onOutput func(string)) (string, map[string]string, error) {
	var b strings.Builder
	b.WriteString("terraform {\n  required_providers {\n")
	names := map[string]bool{}
	i := 0
	for _, addr := range want {
		constraint := ""
		for _, req := range m.RequiredProviders {
			if FullAddress(req.Source) == addr {
				constraint = req.Version
			}
		}
		parts := strings.Split(addr, "/")
		name := parts[len(parts)-1]
		if names[name] {
			i++
			name = fmt.Sprintf("%s%d", name, i)
		}
		names[name] = true
		fmt.Fprintf(&b, "    %s = {\n      source = %q\n", name, strings.TrimPrefix(addr, "registry.terraform.io/"))
		if constraint != "" {
			fmt.Fprintf(&b, "      version = %q\n", constraint)
		}
		b.WriteString("    }\n")
	}
	b.WriteString("  }\n}\n")
	sum := sha256.Sum256([]byte(b.String()))
	dir := filepath.Join(s.CacheDir, "work", hex.EncodeToString(sum[:8]))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(b.String()), 0o644); err != nil {
		return "", nil, err
	}
	lock := filepath.Join(dir, ".terraform.lock.hcl")
	if _, err := os.Stat(lock); err != nil {
		out, err := s.Runner.InitScratch(ctx, dir, onOutput)
		if err != nil {
			return "", nil, err
		}
		if out.ExitCode != 0 {
			return "", nil, out.Err()
		}
	}
	return dir, ReadLockFile(lock), nil
}

// LookupResult is a schema found for a type.
type LookupResult struct {
	Kind     string // resource, data, ephemeral, provider
	Type     string
	Provider string
	Version  string
	Schema   *tfjson.Schema
	// Suggestions are similar type names when the type does not exist.
	Suggestions []string
}

// Find looks a type up in loaded provider schemas.
func Find(loaded map[string]Loaded, kind, typ string) (LookupResult, bool) {
	res := LookupResult{Kind: kind, Type: typ}
	var candidates []string
	for _, l := range loaded {
		var table map[string]*tfjson.Schema
		switch kind {
		case "data":
			table = l.Schema.DataSourceSchemas
		case "ephemeral":
			table = l.Schema.EphemeralResourceSchemas
		case "provider":
			if l.Schema.ConfigSchema != nil && strings.HasSuffix(l.Address, "/"+typ) {
				res.Provider, res.Version, res.Schema = l.Address, l.Version, l.Schema.ConfigSchema
				return res, true
			}
			continue
		default:
			table = l.Schema.ResourceSchemas
		}
		if sc, ok := table[typ]; ok {
			res.Provider, res.Version, res.Schema = l.Address, l.Version, sc
			return res, true
		}
		for name := range table {
			candidates = append(candidates, name)
		}
	}
	res.Suggestions = Suggest(typ, candidates, 5)
	return res, false
}

// IsOverrideFile reports whether Terraform merges a file into the blocks
// of other files (override.tf, *_override.tf): its blocks are partial and
// repeat addresses on purpose.
func IsOverrideFile(name string) bool {
	name = filepath.Base(name)
	for _, n := range []string{"override.tf", "override.tf.json"} {
		if name == n || strings.HasSuffix(name, "_"+n) {
			return true
		}
	}
	return false
}
