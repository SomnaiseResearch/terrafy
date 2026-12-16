package terraform

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

// VirtualPlanOptions say which two versions of a root module a virtual
// plan compares.
type VirtualPlanOptions struct {
	// HeadRoot is the project with the change, usually the working tree.
	HeadRoot string
	// BaseRoot is a copy of the project before the change. Empty, or a copy
	// without the module, plans every object of the change as new.
	BaseRoot string
	// Module is the root module's directory relative to both roots.
	Module string
	// VarFiles are variable files (absolute, or relative to the module),
	// read after terraform.tfvars and *.auto.tfvars. A file in the project
	// is read from each version; one the base version lacks (or one outside
	// the project) describes the environment and is read on both sides.
	VarFiles []string
	// OnOutput streams the output of terraform init (may be nil).
	OnOutput func(string)
}

// VirtualPlan is what a change does to every object of a root module,
// planned without credentials, state or cloud: the base version is applied
// with mocked providers into a test state, and the change is planned
// against that state. Terraform itself evaluates both versions, follows the
// moved and removed blocks and compares the objects, so a refactor that
// changes nothing shows only moves, and every other change shows with the
// arguments it changes. Mocks name each object in their values, so a
// reference that switches objects shows too.
type VirtualPlan struct {
	Module string `json:"module"`
	// BaseMissing is true when the base has no such module: every object
	// is new.
	BaseMissing bool           `json:"base_missing,omitempty"`
	Objects     []ObjectChange `json:"objects"`
	// Data lists the data sources of the root module that the change reads
	// with other arguments; their mocked results stay the same, the real
	// ones may not.
	Data    []DataChange   `json:"data,omitempty"`
	Outputs []OutputChange `json:"outputs,omitempty"`
	// MoveHints are moved blocks for a destroyed object and a new one of
	// the same type that look like the same object.
	MoveHints []string `json:"move_hints,omitempty"`
	// Imports are the targets of import blocks, which the virtual plan
	// leaves out: a mocked provider cannot import.
	Imports []string `json:"imports,omitempty"`
	// PolicyDocuments counts the root module's aws_iam_policy_document data
	// sources, which the real AWS provider computes, offline.
	PolicyDocuments int `json:"policy_documents,omitempty"`
	// Replacements says whether the real AWS provider planned the change
	// offline to tell which updates replace an object, or why not.
	Replacements string `json:"replacements,omitempty"`
	// Errors are Terraform's errors; with any, the plan is incomplete.
	Errors   []string `json:"errors,omitempty"`
	Warnings []string `json:"warnings,omitempty"`

	// Plan holds the resource and output changes in the format of
	// terraform show -json; Analysis rates them.
	Plan     *tfjson.Plan `json:"-"`
	Analysis *Analysis    `json:"-"`
}

// Changes reports whether the change creates, updates, replaces or deletes
// an object, reads a data source with other arguments or changes an
// output. Moves and removed blocks alone change no infrastructure.
func (v *VirtualPlan) Changes() bool {
	for _, o := range v.Objects {
		switch o.Action {
		case "create", "update", "replace", "delete":
			return true
		}
	}
	return len(v.Data) > 0 || len(v.Outputs) > 0
}

// VirtualPlan plans a change of a root module against the base version
// without credentials, state or cloud; see VirtualPlan. It needs Terraform
// 1.11 or later, whose tests can share a state between run blocks of
// different modules.
func (r *Runner) VirtualPlan(ctx context.Context, o VirtualPlanOptions) (*VirtualPlan, error) {
	if r == nil || r.Bin == nil {
		return nil, ErrNotFound
	}
	if r.Bin.IsTofu() || !meets(r.Bin.Version, ">= 1.11.0") {
		return nil, fmt.Errorf("virtual plans need Terraform 1.11 or later (a test state shared between run blocks); found %s", r.Bin.Display())
	}
	mod := filepath.Clean(o.Module)
	if filepath.IsAbs(mod) || strings.HasPrefix(mod, "..") {
		return nil, fmt.Errorf("the module %s is outside the project", o.Module)
	}
	vp := &VirtualPlan{Module: filepath.ToSlash(mod)}
	work, err := os.MkdirTemp("", "terrafy-vplan-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	if err := copyConfig(o.HeadRoot, work); err != nil {
		return nil, fmt.Errorf("copy the project: %w", err)
	}
	headDir := filepath.Join(work, mod)
	head, err := ScanModule(headDir)
	if err != nil || len(head.Files) == 0 {
		return nil, fmt.Errorf("%s has no Terraform files", vp.Module)
	}
	baseDir := ""
	var base *Module
	if o.BaseRoot != "" {
		baseRoot := filepath.Join(work, vplanBaseDir)
		if err := copyConfig(o.BaseRoot, baseRoot); err != nil {
			return nil, fmt.Errorf("copy the base version: %w", err)
		}
		if m, err := ScanModule(filepath.Join(baseRoot, mod)); err == nil && len(m.Files) > 0 {
			baseDir, base = m.Dir, m
		}
	}
	vp.BaseMissing = base == nil
	emptyState := filepath.Join(work, vplanEmptyState)
	if err := os.WriteFile(emptyState, []byte(`{"version":4,"terraform_version":"1.11.0","serial":1,"lineage":"terrafy-virtual-plan","outputs":{},"resources":[],"check_results":null}`), 0o600); err != nil {
		return nil, err
	}
	var clean sanitized
	if err := sanitizeTree(work, emptyState, &clean); err != nil {
		return nil, err
	}
	// Only the change's own import blocks matter: the base's imported
	// objects are in its state already.
	vp.Imports = clean.imports[filepath.Clean(headDir)]
	sort.Strings(vp.Imports)
	sides := []*vplanSide{{name: "head", dir: headDir, m: head}}
	if base != nil {
		sides = append(sides, &vplanSide{name: "base", dir: baseDir, m: base})
	}
	for _, s := range sides {
		if err := s.prepare(sideVarFiles(o, work, s.name)); err != nil {
			return nil, fmt.Errorf("%s: %w", s.label(), err)
		}
		if s.name == "head" {
			vp.PolicyDocuments = s.policyDocs
		}
	}
	baseSource := ""
	if base != nil {
		rel, err := filepath.Rel(headDir, baseDir)
		if err != nil {
			return nil, err
		}
		baseSource = filepath.ToSlash(rel)
		if !strings.HasPrefix(baseSource, "../") {
			baseSource = "./" + baseSource
		}
	}
	// A first test file names the base module, so init installs its modules
	// and providers too.
	spec := vplanSpec{baseSource: baseSource, sides: sides}
	if err := os.WriteFile(filepath.Join(headDir, vplanTestFile), []byte(spec.render()), 0o644); err != nil {
		return nil, err
	}
	if out, err := r.InitScratch(ctx, headDir, o.OnOutput); err != nil || out.ExitCode != 0 {
		msg := "init failed"
		if out != nil {
			msg += ": " + firstErrorLine(out.Combined())
		}
		return nil, errors.New(msg)
	}
	// Modules from registries and git arrive with init, and the base
	// version is applied: their provisioners must not run either.
	if modules := filepath.Join(headDir, ".terraform", "modules"); dirExists(modules) {
		if err := sanitizeTree(modules, emptyState, &clean); err != nil {
			return nil, err
		}
	}
	if err := spec.complete(ctx, r, headDir); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(headDir, vplanTestFile), []byte(spec.render()), 0o644); err != nil {
		return nil, err
	}
	env := append(append([]string{}, offlineEnv...), "CHECKPOINT_DISABLE=1")
	out, err := r.Run(ctx, headDir, []string{"test", "-json", "-verbose", "-no-color", "-filter=" + vplanTestFile}, RunOptions{Env: env})
	if err != nil && out == nil {
		return nil, err
	}
	res := parseVirtualTest(out.Stdout, work, mod)
	if res.plan == nil && len(res.errors) == 0 {
		res.errors = append(res.errors, oneLineOf(lastLinesOf(out.Combined(), 6), 400))
	}
	vp.Errors, vp.Warnings = res.errors, res.warnings
	if res.plan != nil {
		vp.Plan = res.plan
		vp.Analysis = Analyze(res.plan)
		vp.MoveHints = vp.Analysis.MoveHints
		vp.build(spec.schemas, spec.protected(clean.protected))
		switch {
		case spec.awsLocal == "" || base == nil:
		case res.real != nil:
			vp.markReplacements(res.real)
			vp.Replacements = "checked with the AWS provider"
		default:
			vp.Replacements = "not checked: " + strings.Join(res.realErrors, "; ")
			if len(res.realErrors) == 0 {
				vp.Replacements = "not checked: the provider's offline plan did not run"
			}
		}
	}
	return vp, nil
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// vplanSide is one version of the root module in the scratch copy.
type vplanSide struct {
	name       string // "head" or "base"
	dir        string
	m          *Module
	vars       map[string]string // variable name -> HCL value
	policyDocs int
	overrides  []vplanOverride
}

type vplanOverride struct {
	kind, target string
	values       map[string]string
}

func (s *vplanSide) label() string {
	if s.name == "base" {
		return "the base version"
	}
	return "the change"
}

// prepare reads the side's variable values, removes the files Terraform
// would load by itself, makes policy documents real and adds the outputs
// that show the data sources' arguments.
func (s *vplanSide) prepare(varFiles []string) error {
	vals, err := varValues(s.dir, varFiles)
	if err != nil {
		return err
	}
	removeVarFiles(s.dir)
	removeTestFiles(s.dir)
	s.vars = map[string]string{}
	for _, v := range s.m.Variables {
		if val, ok := vals[v.Name]; ok {
			s.vars[v.Name] = val
		} else if !v.HasDefault {
			s.vars[v.Name] = placeholder(v.Name, v.Type)
		}
	}
	n, _, err := redirectPolicyDocs(s.dir, s.m)
	if err != nil {
		return err
	}
	s.policyDocs = n
	return writeDataOutputs(s.dir, s.m)
}

// sideVarFiles maps the variable files to one side's copy.
func sideVarFiles(o VirtualPlanOptions, work, side string) []string {
	var out []string
	for _, f := range o.VarFiles {
		if !filepath.IsAbs(f) {
			f = filepath.Join(o.HeadRoot, o.Module, f)
		}
		rel, err := filepath.Rel(o.HeadRoot, f)
		if err != nil || strings.HasPrefix(rel, "..") {
			out = append(out, f)
			continue
		}
		copied := filepath.Join(work, rel)
		if side == "base" {
			copied = filepath.Join(work, vplanBaseDir, rel)
		}
		if _, err := os.Stat(copied); err == nil {
			out = append(out, copied)
		} else {
			out = append(out, f)
		}
	}
	return out
}

// removeTestFiles deletes the module's own tests: they are not part of the
// virtual plan, and init would install the modules they use.
func removeTestFiles(dir string) {
	for _, d := range []string{dir, filepath.Join(dir, "tests")} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if !e.IsDir() && (strings.HasSuffix(e.Name(), ".tftest.hcl") || strings.HasSuffix(e.Name(), ".tftest.json")) {
				_ = os.Remove(filepath.Join(d, e.Name()))
			}
		}
	}
}

// vplanSpec is the generated test: mocked providers and two run blocks.
type vplanSpec struct {
	baseSource string
	sides      []*vplanSide
	providers  []vplanProvider
	schemas    *tfjson.ProviderSchemas
	trees      map[string]*vplanTree
	// awsLocal is the local name of hashicorp/aws in the change's root
	// module, with its aliases: a third run block plans the change with
	// the real provider, offline, to see which updates replace an object.
	awsLocal   string
	awsAliases []string
}

// protected returns the configuration addresses of the base version's
// resources that had prevent_destroy = true.
func (s *vplanSpec) protected(byDir map[string][]string) map[string]bool {
	out := map[string]bool{}
	if s.trees == nil || s.trees["base"] == nil {
		return out
	}
	for _, mod := range s.trees["base"].modules {
		for _, addr := range byDir[filepath.Clean(mod.m.Dir)] {
			out[mod.path+addr] = true
		}
	}
	return out
}

type vplanProvider struct {
	local   string
	aliases []string
	body    string
}

func (s *vplanSpec) side(name string) *vplanSide {
	for _, sd := range s.sides {
		if sd.name == name {
			return sd
		}
	}
	return nil
}

// render writes the test file.
func (s *vplanSpec) render() string {
	var b strings.Builder
	b.WriteString("# Written by Terrafy for a virtual plan: the base version is applied with mocked\n" +
		"# providers into a test state, and the change is planned against it. No cloud is reached.\n")
	for _, p := range s.providers {
		fmt.Fprintf(&b, "mock_provider %q {\n%s}\n", p.local, p.body)
		for _, a := range p.aliases {
			fmt.Fprintf(&b, "mock_provider %q {\n  alias = %q\n%s}\n", p.local, a, p.body)
		}
	}
	run := func(sd *vplanSide, command string) {
		fmt.Fprintf(&b, "\nrun %q {\n  command   = %s\n  state_key = %q\n", sd.name, command, vplanStateKey)
		if sd.name == "base" {
			fmt.Fprintf(&b, "  module {\n    source = %q\n  }\n", s.baseSource)
		}
		if len(sd.vars) > 0 {
			names := make([]string, 0, len(sd.vars))
			for n := range sd.vars {
				names = append(names, n)
			}
			sort.Strings(names)
			b.WriteString("  variables {\n")
			for _, n := range names {
				fmt.Fprintf(&b, "    %s = %s\n", n, sd.vars[n])
			}
			b.WriteString("  }\n")
		}
		for _, ov := range sd.overrides {
			renderOverride(&b, ov.kind, ov.target, ov.values, "  ")
		}
		b.WriteString("}\n")
	}
	if base := s.side("base"); base != nil {
		run(base, "apply")
	}
	head := s.side("head")
	run(head, "plan")
	if s.awsLocal != "" && s.side("base") != nil {
		// The real AWS provider, offline: fake credentials, no account
		// lookup, an endpoint that refuses connections. It plans the change
		// against the same state without refreshing, and data sources read
		// their mocked values, so no API is called; what it replaces is what
		// a real plan would replace.
		real := func(alias string) string {
			return fmt.Sprintf("\nprovider %q {\n  alias                       = %q\n  region                      = \"us-east-1\"\n"+
				"  access_key                  = \"terrafy-offline\"\n  secret_key                  = \"terrafy-offline\"\n%s}\n", s.awsLocal, alias, offlineProvider)
		}
		b.WriteString(real(vplanRealAlias))
		mapping := []string{fmt.Sprintf("    %s = %s.%s", s.awsLocal, s.awsLocal, vplanRealAlias)}
		for _, a := range s.awsAliases {
			b.WriteString(real(vplanRealAlias + "_" + a))
			mapping = append(mapping, fmt.Sprintf("    %s.%s = %s.%s_%s", s.awsLocal, a, s.awsLocal, vplanRealAlias, a))
		}
		fmt.Fprintf(&b, "\nrun %q {\n  command   = plan\n  state_key = %q\n  providers = {\n%s\n  }\n  plan_options {\n    refresh = false\n  }\n",
			vplanRealRun, vplanStateKey, strings.Join(mapping, "\n"))
		if len(head.vars) > 0 {
			names := make([]string, 0, len(head.vars))
			for n := range head.vars {
				names = append(names, n)
			}
			sort.Strings(names)
			b.WriteString("  variables {\n")
			for _, n := range names {
				fmt.Fprintf(&b, "    %s = %s\n", n, head.vars[n])
			}
			b.WriteString("  }\n")
		}
		for _, ov := range head.overrides {
			if ov.kind == "data" {
				renderOverride(&b, ov.kind, ov.target, ov.values, "  ")
			}
		}
		b.WriteString("}\n")
	}
	return b.String()
}

// complete fills in what init made known: the providers to mock (those of
// called modules too), the provider schemas and, from them, values for the
// computed attributes of every data source that name it.
func (s *vplanSpec) complete(ctx context.Context, r *Runner, headDir string) error {
	locked := ReadLockFile(filepath.Join(headDir, ".terraform.lock.hcl"))
	if len(locked) == 0 {
		// Every provider must be mocked, and the lock file names them all
		// after init; without it one (external, local-exec in a module)
		// could run for real.
		for _, sd := range s.sides {
			for _, src := range moduleProviders(sd.m) {
				if !IsBuiltinProvider(src) {
					return fmt.Errorf("init wrote no lock file, so the providers to mock are unknown")
				}
			}
		}
	}
	trees, err := moduleTrees(headDir)
	if err != nil {
		return err
	}
	s.trees = trees
	// Every locked provider is mocked. A mock_provider only replaces a
	// provider the module under test declares, so the providers only called
	// modules require are declared in each side's root.
	locals := map[string]string{} // local name -> full address
	aliases := map[string]map[string]bool{}
	for _, sd := range s.sides {
		for name, req := range sd.m.RequiredProviders {
			locals[name] = FullAddress(req.Source)
		}
		for _, cfg := range sd.m.ProviderConfigs {
			if l, a, ok := strings.Cut(cfg, "."); ok && a != vplanOffline {
				if aliases[l] == nil {
					aliases[l] = map[string]bool{}
				}
				aliases[l][a] = true
			}
		}
	}
	var addrs []string
	for addr := range locked {
		addrs = append(addrs, FullAddress(addr))
	}
	sort.Strings(addrs)
	for _, sd := range s.sides {
		var decl strings.Builder
		for _, addr := range addrs {
			local := addr[strings.LastIndex(addr, "/")+1:]
			if req, ok := sd.m.RequiredProviders[local]; ok {
				if FullAddress(req.Source) != addr {
					return fmt.Errorf("a called module needs %s, whose name %s uses for another provider", addr, sd.label())
				}
				continue
			}
			declared := false
			for _, req := range sd.m.RequiredProviders {
				declared = declared || FullAddress(req.Source) == addr
			}
			if declared {
				continue
			}
			fmt.Fprintf(&decl, "    %s = { source = %q }\n", local, addr)
			locals[local] = addr
		}
		if decl.Len() > 0 {
			text := "# Written by Terrafy so the virtual plan also mocks the providers of called modules.\nterraform {\n  required_providers {\n" + decl.String() + "  }\n}\n"
			if err := os.WriteFile(filepath.Join(sd.dir, "zz_terrafy_mock_providers.tf"), []byte(text), 0o644); err != nil {
				return err
			}
		}
	}
	out, err := r.Run(ctx, headDir, []string{"providers", "schema", "-json"}, RunOptions{})
	if err != nil {
		return err
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("provider schemas: %s", firstErrorLine(out.Combined()))
	}
	var schemas tfjson.ProviderSchemas
	if err := json.Unmarshal([]byte(out.Stdout), &schemas); err != nil {
		return fmt.Errorf("parse provider schemas: %w", err)
	}
	s.schemas = &schemas
	if head := s.side("head"); head != nil {
		for name, addr := range locals {
			if addr == FullAddress("hashicorp/aws") {
				if _, declared := head.m.RequiredProviders[name]; declared || name == "aws" {
					s.awsLocal = name
				}
			}
		}
		if s.awsLocal != "" {
			for _, cfg := range head.m.ProviderConfigs {
				if l, a, ok := strings.Cut(cfg, "."); ok && l == s.awsLocal && a != vplanOffline {
					s.awsAliases = append(s.awsAliases, a)
				}
			}
			sort.Strings(s.awsAliases)
		}
	}
	// Format values for attributes that configurations pass to functions or
	// that providers validate, from every module of both versions.
	defaults := map[string]map[string]string{}
	for _, t := range trees {
		for _, mod := range t.modules {
			for k, vals := range mockDefaults(mod.m) {
				if defaults[k] == nil {
					defaults[k] = map[string]string{}
				}
				for a, v := range vals {
					defaults[k][a] = v
				}
			}
		}
	}
	names := make([]string, 0, len(locals))
	for l := range locals {
		names = append(names, l)
	}
	sort.Strings(names)
	for _, l := range names {
		if IsBuiltinProvider(locals[l]) {
			continue
		}
		p := vplanProvider{local: l, body: mockBody(defaults, l)}
		for a := range aliases[l] {
			p.aliases = append(p.aliases, a)
		}
		sort.Strings(p.aliases)
		s.providers = append(s.providers, p)
	}
	for _, sd := range s.sides {
		t := trees[sd.name]
		if t == nil {
			continue
		}
		for _, mod := range t.modules {
			sd.overrides = append(sd.overrides, s.dataOverrides(mod)...)
			if sd.name == "base" {
				sd.overrides = append(sd.overrides, s.resourceOverrides(mod, defaults)...)
			}
		}
	}
	return nil
}

// mockBody renders the mock_resource and mock_data blocks with format
// values for one provider's types.
func mockBody(defaults map[string]map[string]string, local string) string {
	var keys []string
	for k := range defaults {
		if _, typ, _ := strings.Cut(k, " "); strings.HasPrefix(typ, local+"_") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		kind, typ, _ := strings.Cut(k, " ")
		fmt.Fprintf(&b, "  mock_%s %q {\n    defaults = {\n", kind, typ)
		var attrs []string
		for a := range defaults[k] {
			attrs = append(attrs, a)
		}
		sort.Strings(attrs)
		for _, a := range attrs {
			fmt.Fprintf(&b, "      %s = %s\n", a, defaults[k][a])
		}
		b.WriteString("    }\n  }\n")
	}
	return b.String()
}

// dataOverrides gives every data source of a module values that name it.
// Data sources are read in both run blocks, and a mock's random values
// would differ between them. Policy documents of the root module stay real
// and terraform_remote_state reads its rewritten defaults.
func (s *vplanSpec) dataOverrides(mod vplanModule) []vplanOverride {
	var out []vplanOverride
	for _, d := range mod.m.DataSources {
		if d.Type == "terraform_remote_state" || (mod.path == "" && d.Type == "aws_iam_policy_document") {
			continue
		}
		_, src := mod.m.ProviderFor(d.Type, d.Provider)
		ps := s.schemas.Schemas[FullAddress(src)]
		if ps == nil || ps.DataSourceSchemas[d.Type] == nil || ps.DataSourceSchemas[d.Type].Block == nil {
			continue
		}
		addr := mod.path + "data." + d.Type + "." + d.Name
		vals := map[string]string{}
		for name, a := range ps.DataSourceSchemas[d.Type].Block.Attributes {
			if a.Computed {
				vals[name] = mockAttrLiteral(addr, d.Type, name, a)
			}
		}
		if len(vals) > 0 {
			out = append(out, vplanOverride{kind: "data", target: addr, values: vals})
		}
	}
	return out
}

// resourceOverrides gives the base version's resources values that name
// them: computed strings read "computed:aws_sqs_queue.jobs.arn", and the
// attributes configurations pass to functions or providers check get a
// value of the right format, per object (each role its own ARN, each
// network its own CIDR block). The change's plan keeps them for objects
// that exist, so a reference that switches objects shows, and the plan
// says which object a value comes from instead of a random string.
func (s *vplanSpec) resourceOverrides(mod vplanModule, defaults map[string]map[string]string) []vplanOverride {
	var out []vplanOverride
	for _, res := range mod.m.Resources {
		addr := mod.path + res.Type + "." + res.Name
		vals := map[string]string{}
		_, src := mod.m.ProviderFor(res.Type, res.Provider)
		if ps := s.schemas.Schemas[FullAddress(src)]; ps != nil && ps.ResourceSchemas[res.Type] != nil && ps.ResourceSchemas[res.Type].Block != nil {
			for name, a := range ps.ResourceSchemas[res.Type].Block.Attributes {
				if a.Computed && a.AttributeNestedType == nil && a.AttributeType == cty.String {
					vals[name] = mockAttrLiteral(addr, res.Type, name, a)
				}
			}
		}
		for a := range defaults["resource "+res.Type] {
			vals[a] = uniqueFormatValue(addr, res.Type, a)
		}
		if len(vals) > 0 {
			out = append(out, vplanOverride{kind: "resource", target: addr, values: vals})
		}
	}
	return out
}

// vplanModule is a module of one side with its address prefix
// ("module.network." or "" for the root).
type vplanModule struct {
	path string
	m    *Module
}

type vplanTree struct{ modules []vplanModule }

// moduleTrees reads .terraform/modules/modules.json after init: the
// modules of the change and those of the base version, which Terraform
// installed as the base run block's module.
func moduleTrees(headDir string) (map[string]*vplanTree, error) {
	trees := map[string]*vplanTree{"head": {}, "base": {}}
	data, err := os.ReadFile(filepath.Join(headDir, ".terraform", "modules", "modules.json"))
	if err != nil {
		// No module calls: only the root.
		m, err := ScanModule(headDir)
		if err != nil {
			return nil, err
		}
		trees["head"].modules = append(trees["head"].modules, vplanModule{m: m})
		return trees, nil
	}
	var manifest struct {
		Modules []struct {
			Key, Dir string
		}
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("modules.json: %w", err)
	}
	basePrefix := "test." + strings.TrimSuffix(vplanTestFile, ".tftest.hcl") + ".base"
	hasRoot := false
	for _, e := range manifest.Modules {
		side, key := "head", e.Key
		switch {
		case key == basePrefix || strings.HasPrefix(key, basePrefix+"."):
			side, key = "base", strings.TrimPrefix(strings.TrimPrefix(key, basePrefix), ".")
		case strings.HasPrefix(key, "test."+strings.TrimSuffix(vplanTestFile, ".tftest.hcl")+"."):
			continue // another run block of the generated test (there is none)
		}
		// The module's own tests were removed from the copy, so any other
		// key starting with "test." is a module call named test.
		dir := e.Dir
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(headDir, dir)
		}
		m, err := ScanModule(dir)
		if err != nil {
			continue
		}
		path := ""
		if key != "" {
			for _, part := range strings.Split(key, ".") {
				path += "module." + part + "."
			}
		}
		if side == "head" && key == "" {
			hasRoot = true
		}
		trees[side].modules = append(trees[side].modules, vplanModule{path: path, m: m})
	}
	if !hasRoot {
		m, err := ScanModule(headDir)
		if err != nil {
			return nil, err
		}
		trees["head"].modules = append(trees["head"].modules, vplanModule{m: m})
	}
	return trees, nil
}

// vplanResult is what the test run printed.
type vplanResult struct {
	plan             *tfjson.Plan
	errors, warnings []string
	// real is the plan of the change with the real AWS provider, offline;
	// realErrors say why it is missing.
	real       *tfjson.Plan
	realErrors []string
	// teardown is set once Terraform cleans up the test state: what it
	// reports then is not about the change.
	teardown bool
}

// parseVirtualTest reads terraform test -json -verbose output: the plan of
// the head run block, and the errors and warnings of both.
func parseVirtualTest(stdout, work, mod string) vplanResult {
	var res vplanResult
	rd := bufio.NewReader(strings.NewReader(stdout))
	for {
		line, err := rd.ReadString('\n')
		line = strings.TrimSpace(line)
		if line != "" {
			res.add(line, work, mod)
		}
		if err != nil {
			break
		}
	}
	return res
}

func (res *vplanResult) add(line, work, mod string) {
	var msg struct {
		Level   string          `json:"@level"`
		Message string          `json:"@message"`
		Run     string          `json:"@testrun"`
		Type    string          `json:"type"`
		Plan    json.RawMessage `json:"test_plan"`
		TestRun *struct {
			Progress string `json:"progress"`
		} `json:"test_run"`
		Diagnostic *struct {
			Severity string `json:"severity"`
			Summary  string `json:"summary"`
			Detail   string `json:"detail"`
			Range    *struct {
				Filename string `json:"filename"`
				Start    struct {
					Line int `json:"line"`
				} `json:"start"`
			} `json:"range"`
		} `json:"diagnostic"`
	}
	if json.Unmarshal([]byte(line), &msg) != nil {
		return
	}
	if msg.TestRun != nil && msg.TestRun.Progress == "teardown" {
		res.teardown = true
	}
	if res.teardown || strings.Contains(msg.Message, "left some resources in state") {
		return
	}
	if msg.Run == vplanRealRun {
		switch {
		case msg.Type == "test_plan" && len(msg.Plan) > 0:
			var p struct {
				ResourceChanges []*tfjson.ResourceChange `json:"resource_changes"`
			}
			if json.Unmarshal(msg.Plan, &p) == nil {
				res.real = &tfjson.Plan{FormatVersion: "1.2", ResourceChanges: p.ResourceChanges}
			}
		case msg.Diagnostic != nil && msg.Diagnostic.Severity == "error":
			res.realErrors = appendUnique(res.realErrors, oneLineOf(msg.Diagnostic.Summary+": "+msg.Diagnostic.Detail, 200))
		}
		return
	}
	switch {
	case msg.Type == "test_plan" && msg.Run == "head" && len(msg.Plan) > 0:
		var p struct {
			ResourceChanges []*tfjson.ResourceChange  `json:"resource_changes"`
			OutputChanges   map[string]*tfjson.Change `json:"output_changes"`
		}
		if json.Unmarshal(msg.Plan, &p) == nil {
			res.plan = &tfjson.Plan{FormatVersion: "1.2", ResourceChanges: p.ResourceChanges, OutputChanges: p.OutputChanges}
		}
	case msg.Diagnostic == nil && msg.Level == "error" && msg.Message != "":
		res.errors = appendUnique(res.errors, oneLineOf(msg.Message, 300))
	case msg.Diagnostic != nil && (msg.Diagnostic.Severity == "error" || msg.Diagnostic.Severity == "warning"):
		d := msg.Diagnostic
		// Removed blocks show as objects that leave the state.
		if strings.HasPrefix(d.Summary, "Some objects will no longer be managed by Terraform") {
			return
		}
		text := d.Summary
		if d.Detail != "" {
			text += ": " + oneLineOf(d.Detail, 300)
		}
		if d.Range != nil && d.Range.Filename != "" {
			text = fmt.Sprintf("%s line %d: %s", displayPath(d.Range.Filename, work, mod), d.Range.Start.Line, text)
		}
		if msg.Run == "base" {
			text = "base version: " + text
		}
		if d.Severity == "error" {
			res.errors = appendUnique(res.errors, text)
		} else {
			res.warnings = appendUnique(res.warnings, text)
		}
	}
}

// displayPath turns a file name relative to the scratch copy's module into
// one relative to the project, marking files of the base version.
func displayPath(name, work, mod string) string {
	p := filepath.Clean(filepath.Join(work, mod, filepath.FromSlash(name)))
	rel, err := filepath.Rel(work, p)
	if err != nil || strings.HasPrefix(rel, "..") {
		return name
	}
	rel = filepath.ToSlash(rel)
	if after, ok := strings.CutPrefix(rel, vplanBaseDir+"/"); ok {
		return after + " (base)"
	}
	return rel
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}
