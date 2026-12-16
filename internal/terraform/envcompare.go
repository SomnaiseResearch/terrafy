package terraform

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// EnvSide is one environment of a comparison: a root module in a
// workspace, with its variable files and its state.
type EnvSide struct {
	// Label names the environment in the report: the workspace when it
	// is not default, else the directory's name.
	Label  string
	Module *Module
	// VarFiles are this environment's own .tfvars files, loaded after
	// terraform.tfvars and *.auto.tfvars.
	VarFiles []string
	// StatePath is the environment's state; empty when there is none to
	// read.
	StatePath string
	// Loaded are the provider schemas of the module, to mask secrets; may
	// be nil.
	Loaded map[string]Loaded
}

// EnvDifference is one way two environments differ.
type EnvDifference struct {
	// Area is modules, providers, terraform, inputs, code, deployed or
	// secrets.
	Area string `json:"area"`
	Name string `json:"name"`
	A    string `json:"a"`
	B    string `json:"b"`
	// Where is the code location, when one side declares it.
	Where string `json:"where,omitempty"`
}

// EnvComparison is what differs between two environments.
type EnvComparison struct {
	A, B        string
	Differences []EnvDifference
	// ObjectsA and ObjectsB count the deployed objects; -1 when the state
	// was not read.
	ObjectsA, ObjectsB int
}

// absent stands for a side that has no such thing.
const absent = "(none)"

// CompareEnvs compares two environments: module calls and their
// versions, provider constraints and locked versions, the Terraform
// version and backend, input values, the resources the code declares
// (when the environments are different directories), the deployed objects
// and their settings, and secrets both states hold with the same value.
// Values that differ only by the environments' names (app-stage-db,
// app-prod-db) count as the same, and secret values are never shown.
func CompareEnvs(a, b EnvSide) (*EnvComparison, error) {
	c := &EnvComparison{A: a.Label, B: b.Label, ObjectsA: -1, ObjectsB: -1}
	same := envNormalizer(a.Label, b.Label)
	add := func(area, name, va, vb, where string) {
		c.Differences = append(c.Differences, EnvDifference{Area: area, Name: name, A: va, B: vb, Where: where})
	}
	sameDir := filepath.Clean(a.Module.Dir) == filepath.Clean(b.Module.Dir)
	if !sameDir {
		compareModuleCalls(a, b, add)
		compareProviders(a.Module, b.Module, add)
		if a.Module.RequiredVersion != b.Module.RequiredVersion {
			add("terraform", "required_version", orAbsent(a.Module.RequiredVersion), orAbsent(b.Module.RequiredVersion), "")
		}
		if backendOf(a.Module) != backendOf(b.Module) {
			add("terraform", "backend", backendOf(a.Module), backendOf(b.Module), "")
		}
	}
	if err := compareInputs(a, b, same, add); err != nil {
		return nil, err
	}
	if !sameDir {
		compareBlocks(a.Module, b.Module, add)
	}
	if a.StatePath != "" && b.StatePath != "" {
		oa, err := readStateObjects(a.StatePath)
		if err != nil {
			return nil, fmt.Errorf("the state of %s: %w", a.Label, err)
		}
		ob, err := readStateObjects(b.StatePath)
		if err != nil {
			return nil, fmt.Errorf("the state of %s: %w", b.Label, err)
		}
		c.ObjectsA, c.ObjectsB = managedCount(oa), managedCount(ob)
		compareDeployed(oa, ob, a.Loaded, b.Loaded, same, add)
	}
	return c, nil
}

func orAbsent(s string) string {
	if s == "" {
		return absent
	}
	return s
}

func backendOf(m *Module) string {
	if m.Backend == "" {
		return "local"
	}
	return m.Backend
}

func managedCount(objs []stateObject) int {
	n := 0
	for _, o := range objs {
		if o.Mode != "data" {
			n++
		}
	}
	return n
}

// compareModuleCalls compares the module calls by name: where they come
// from and which version is in use.
func compareModuleCalls(a, b EnvSide, add func(area, name, va, vb, where string)) {
	base := commonDir(a.Module.Dir, b.Module.Dir)
	describe := func(m *Module, c ModuleCall) string {
		src := c.Source
		if strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../") {
			// Local sources compare by the directory they point at.
			if rel, err := filepath.Rel(base, filepath.Join(m.Dir, src)); err == nil {
				src = filepath.ToSlash(rel)
			}
			return src
		}
		v := installedModuleVersion(m.Dir, c.Name)
		if v == "" {
			v = c.Version
		}
		if v == "" {
			return src
		}
		return src + " " + v
	}
	callsA, callsB := map[string]ModuleCall{}, map[string]ModuleCall{}
	for _, c := range a.Module.ModuleCalls {
		callsA[c.Name] = c
	}
	for _, c := range b.Module.ModuleCalls {
		callsB[c.Name] = c
	}
	for _, name := range unionKeys(callsA, callsB) {
		ca, inA := callsA[name]
		cb, inB := callsB[name]
		switch {
		case !inA:
			add("modules", name, absent, describe(b.Module, cb), fmt.Sprintf("%s:%d", cb.File, cb.Line))
		case !inB:
			add("modules", name, describe(a.Module, ca), absent, fmt.Sprintf("%s:%d", ca.File, ca.Line))
		default:
			if da, db := describe(a.Module, ca), describe(b.Module, cb); da != db {
				add("modules", name, da, db, "")
			}
		}
	}
}

// compareProviders compares the provider constraints and the versions the
// lock files hold.
func compareProviders(a, b *Module, add func(area, name, va, vb, where string)) {
	sources := func(m *Module) map[string]string {
		out := map[string]string{}
		for local, r := range m.RequiredProviders {
			src := r.Source
			if src == "" {
				src = "hashicorp/" + local
			}
			out[strings.TrimPrefix(src, "registry.terraform.io/")] = r.Version
		}
		return out
	}
	reqA, reqB := sources(a), sources(b)
	for _, src := range unionKeys(reqA, reqB) {
		va, inA := reqA[src]
		vb, inB := reqB[src]
		if inA != inB || va != vb {
			if !inA {
				va = absent
			}
			if !inB {
				vb = absent
			}
			add("providers", src+" constraint", orAbsent(va), orAbsent(vb), "")
		}
	}
	for _, addr := range unionKeys(a.Locked, b.Locked) {
		va, vb := a.Locked[addr], b.Locked[addr]
		if va != vb {
			add("providers", strings.TrimPrefix(addr, "registry.terraform.io/")+" locked", orAbsent(va), orAbsent(vb), "")
		}
	}
}

// compareInputs compares the values the variables get: from the variable
// files, else their defaults.
func compareInputs(a, b EnvSide, same func(string) string, add func(area, name, va, vb, where string)) error {
	valsA, err := varValues(a.Module.Dir, a.VarFiles)
	if err != nil {
		return fmt.Errorf("the variable files of %s: %w", a.Label, err)
	}
	valsB, err := varValues(b.Module.Dir, b.VarFiles)
	if err != nil {
		return fmt.Errorf("the variable files of %s: %w", b.Label, err)
	}
	declA, declB := map[string]Variable{}, map[string]Variable{}
	for _, v := range a.Module.Variables {
		declA[v.Name] = v
	}
	for _, v := range b.Module.Variables {
		declB[v.Name] = v
	}
	value := func(vals map[string]string, decl map[string]Variable, name string) string {
		if v, ok := vals[name]; ok {
			return compact(v)
		}
		if d, ok := decl[name]; ok {
			if d.HasDefault {
				return compact(d.Default) + " (default)"
			}
			return "(not set)"
		}
		return absent
	}
	names := map[string]bool{}
	for _, m := range []map[string]Variable{declA, declB} {
		for n := range m {
			names[n] = true
		}
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, name := range sorted {
		va, vb := value(valsA, declA, name), value(valsB, declB, name)
		if declA[name].Sensitive || declB[name].Sensitive || secretName(name) {
			// Secrets compare as written: the same value in both is a
			// finding, not a match.
			if va != vb {
				add("inputs", name, masked, masked, "")
			} else if _, set := valsA[name]; set && va != `""` && va != "null" {
				add("secrets", "var."+name, "same value", "same value", "")
			}
			continue
		}
		if same(strings.TrimSuffix(va, " (default)")) == same(strings.TrimSuffix(vb, " (default)")) {
			continue
		}
		add("inputs", name, va, vb, "")
	}
	return nil
}

// compareBlocks lists the resources and data sources only one side's code
// declares.
func compareBlocks(a, b *Module, add func(area, name, va, vb, where string)) {
	index := func(m *Module) map[string]Block {
		out := map[string]Block{}
		for _, r := range m.Resources {
			out[r.Type+"."+r.Name] = r
		}
		for _, r := range m.DataSources {
			out["data."+r.Type+"."+r.Name] = r
		}
		return out
	}
	ia, ib := index(a), index(b)
	for _, addr := range unionKeys(ia, ib) {
		ra, inA := ia[addr]
		rb, inB := ib[addr]
		switch {
		case !inA:
			add("code", addr, absent, "declared", fmt.Sprintf("%s:%d", rb.File, rb.Line))
		case !inB:
			add("code", addr, "declared", absent, fmt.Sprintf("%s:%d", ra.File, ra.Line))
		}
	}
}

// identityKey are attributes that differ between environments by nature:
// identifiers, names, addresses, timestamps, networks.
var identityKey = regexp.MustCompile(`^(id|arn|name|name_prefix|tags|tags_all|owner_id|account_id|unique_id|etag|hash|endpoint|address|dns_name|hostname|fqdn|url|uri|timeouts|created|updated|status|state)$|(_id|_ids|_arn|_arns|_at|_time|_date|_timestamp|_dns|_dns_name|_endpoint|_url|_uri|_fqdn|_hostname|_address|_ip|_ips|_etag|_hash|_sha|_md5|_checksum|_fingerprint|cidr_block|cidr_blocks|_name|_names|_domain_name)$`)

// compareDeployed compares the deployed objects: which exist on one side
// only, the settings that differ on both, and the secrets both hold with
// the same value.
func compareDeployed(oa, ob []stateObject, la, lb map[string]Loaded, same func(string) string, add func(area, name, va, vb, where string)) {
	ia, ib := map[string]stateObject{}, map[string]stateObject{}
	for _, o := range oa {
		if o.Mode != "data" {
			ia[o.Address] = o
		}
	}
	for _, o := range ob {
		if o.Mode != "data" {
			ib[o.Address] = o
		}
	}
	for _, addr := range unionKeys(ia, ib) {
		xa, inA := ia[addr]
		xb, inB := ib[addr]
		switch {
		case !inA:
			add("deployed", addr, absent, "deployed", "")
			continue
		case !inB:
			add("deployed", addr, "deployed", absent, "")
			continue
		}
		secretA, secretB := secretKeys(xa, la), secretKeys(xb, lb)
		for _, k := range unionKeys(xa.Attributes, xb.Attributes) {
			va, vb := xa.Attributes[k], xb.Attributes[k]
			if secretA[k] || secretB[k] {
				if sa, ok := va.(string); ok && sa != "" {
					if sb, ok := vb.(string); ok && sa == sb {
						add("secrets", addr+" "+k, "same value", "same value", "")
					}
				}
				continue
			}
			if identityKey.MatchString(k) {
				continue
			}
			ta, okA := scalarText(va)
			tb, okB := scalarText(vb)
			if !okA || !okB || same(ta) == same(tb) {
				continue
			}
			add("deployed", addr+" "+k, ta, tb, "")
		}
	}
}

// scalarText renders a string, number or bool; other values are not
// compared (lists and maps hold names and identifiers more often than
// settings).
func scalarText(v any) (string, bool) {
	switch t := v.(type) {
	case nil:
		return "null", true
	case string:
		b, _ := json.Marshal(t)
		return string(b), true
	case float64, bool:
		b, _ := json.Marshal(t)
		return string(b), true
	}
	return "", false
}

// envAliases are the usual spellings of environment names.
var envAliases = [][]string{
	{"prod", "production", "prd", "live"},
	{"stage", "staging", "stg"},
	{"dev", "development", "develop"},
	{"test", "testing", "tst"},
	{"qa"}, {"uat"}, {"sandbox", "sbx"}, {"preview"}, {"demo"},
}

// envNormalizer returns a function that replaces the names of the two
// environments (and their usual spellings) in a value with one token, so
// values that differ only by them compare as the same.
func envNormalizer(a, b string) func(string) string {
	words := map[string]bool{}
	for _, label := range []string{a, b} {
		l := strings.ToLower(label)
		if l == "" || l == "default" {
			continue
		}
		words[l] = true
		for _, group := range envAliases {
			for _, w := range group {
				if w == l {
					for _, alias := range group {
						words[alias] = true
					}
				}
			}
		}
	}
	if len(words) == 0 {
		return func(s string) string { return s }
	}
	list := make([]string, 0, len(words))
	for w := range words {
		list = append(list, regexp.QuoteMeta(w))
	}
	// Longest first, so production wins over prod.
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	re := regexp.MustCompile(`(?i)(^|[^a-z])(` + strings.Join(list, "|") + `)($|[^a-z])`)
	return func(s string) string {
		// Twice, because adjacent matches share a separator.
		s = re.ReplaceAllString(s, "${1}<env>${3}")
		return re.ReplaceAllString(s, "${1}<env>${3}")
	}
}

func compact(s string) string { return strings.Join(strings.Fields(s), " ") }

// commonDir is the deepest directory that holds both directories.
func commonDir(a, b string) string {
	a, b = filepath.Clean(a), filepath.Clean(b)
	for {
		if rel, err := filepath.Rel(a, b); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return a
		}
		parent := filepath.Dir(a)
		if parent == a {
			return a
		}
		a = parent
	}
}

func unionKeys[V any](a, b map[string]V) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range []map[string]V{a, b} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// WorkspaceVarFiles finds the variable files named after a workspace in a
// root module: <workspace>.tfvars in the module or in an env, envs,
// environments, vars or tfvars directory under it.
func WorkspaceVarFiles(dir, workspace string) []string {
	if workspace == "" || workspace == "default" || strings.ContainsAny(workspace, `/\`) {
		return nil
	}
	var out []string
	for _, sub := range []string{".", "env", "envs", "environments", "vars", "tfvars", "config"} {
		for _, ext := range []string{".tfvars", ".tfvars.json"} {
			p := filepath.Join(dir, sub, workspace+ext)
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				out = append(out, p)
			}
		}
	}
	return out
}

// VariableValues returns the HCL source of the values a root module's
// variables get from terraform.tfvars, *.auto.tfvars and the given files,
// later files winning.
func VariableValues(dir string, files []string) (map[string]string, error) {
	return varValues(dir, files)
}
