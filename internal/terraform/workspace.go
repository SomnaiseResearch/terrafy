package terraform

import (
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// Block is a resource or data source block.
type Block struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	EndLine int    `json:"end_line"`
	Count   bool   `json:"count,omitempty"`
	ForEach bool   `json:"for_each,omitempty"`
	// Provider is the explicit provider meta-argument, e.g. "aws.west".
	Provider string `json:"provider,omitempty"`
}

// Address returns "type.name".
func (b Block) Address() string { return b.Type + "." + b.Name }

// ModuleCall is a module block.
type ModuleCall struct {
	Name    string `json:"name"`
	Source  string `json:"source"`
	Version string `json:"version,omitempty"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	// Args are the input variables the call sets (no meta-arguments).
	Args []string `json:"args,omitempty"`
}

// Variable is a variable block.
type Variable struct {
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Description string `json:"description,omitempty"`
	HasDefault  bool   `json:"has_default"`
	// Default is the source text of the default, when there is one.
	Default   string `json:"default,omitempty"`
	Sensitive bool   `json:"sensitive,omitempty"`
	File      string `json:"file"`
	Line      int    `json:"line"`
}

// OutputBlock is an output block.
type OutputBlock struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Sensitive   bool   `json:"sensitive,omitempty"`
	File        string `json:"file"`
	Line        int    `json:"line"`
}

// ProviderReq is one entry of required_providers.
type ProviderReq struct {
	Source  string `json:"source"`
	Version string `json:"version,omitempty"`
}

// Module is one directory of Terraform files.
type Module struct {
	Dir               string                 `json:"dir"`
	Rel               string                 `json:"rel"`
	Files             []string               `json:"files"`
	Resources         []Block                `json:"resources,omitempty"`
	DataSources       []Block                `json:"data_sources,omitempty"`
	Ephemeral         []Block                `json:"ephemeral,omitempty"`
	ModuleCalls       []ModuleCall           `json:"module_calls,omitempty"`
	Variables         []Variable             `json:"variables,omitempty"`
	Outputs           []OutputBlock          `json:"outputs,omitempty"`
	ProviderConfigs   []string               `json:"provider_configs,omitempty"`
	RequiredProviders map[string]ProviderReq `json:"required_providers,omitempty"`
	RequiredVersion   string                 `json:"required_version,omitempty"`
	Backend           string                 `json:"backend,omitempty"`
	Locked            map[string]string      `json:"locked,omitempty"`
	Initialized       bool                   `json:"initialized"`
	Moved             int                    `json:"moved,omitempty"`
	Removed           int                    `json:"removed,omitempty"`
	Imports           int                    `json:"imports,omitempty"`
	Checks            int                    `json:"checks,omitempty"`
	Locals            []string               `json:"locals,omitempty"`
	Tests             []string               `json:"tests,omitempty"`
	Errors            []string               `json:"errors,omitempty"`
	Root              bool                   `json:"root"`
	UsedBy            []string               `json:"used_by,omitempty"`
}

// Workspace is every module under a root directory.
type Workspace struct {
	Root    string    `json:"root"`
	Modules []*Module `json:"modules"`
}

var skipWalk = map[string]bool{".terraform": true, ".git": true, "node_modules": true, ".terragrunt-cache": true, brand.ProjectDirName: true, "vendor": true}

// Scan indexes every directory containing .tf files below root.
func Scan(root string) (*Workspace, error) {
	ws := &Workspace{Root: root}
	byDir := map[string]*Module{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && (skipWalk[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		dir := filepath.Dir(path)
		switch {
		case strings.HasSuffix(name, ".tf"), strings.HasSuffix(name, ".tf.json"):
			m := byDir[dir]
			if m == nil {
				m = newModule(root, dir)
				byDir[dir] = m
			}
			m.Files = append(m.Files, name)
		case strings.HasSuffix(name, ".tftest.hcl"), strings.HasSuffix(name, ".tftest.json"):
			// Test files live in the module dir or in its tests/ subdir.
			modDir := dir
			if filepath.Base(dir) == "tests" {
				modDir = filepath.Dir(dir)
			}
			m := byDir[modDir]
			if m == nil {
				m = newModule(root, modDir)
				byDir[modDir] = m
			}
			rel, _ := filepath.Rel(modDir, path)
			m.Tests = append(m.Tests, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, m := range byDir {
		if len(m.Files) == 0 {
			continue
		}
		parseModule(m)
		ws.Modules = append(ws.Modules, m)
	}
	sort.Slice(ws.Modules, func(i, j int) bool { return ws.Modules[i].Rel < ws.Modules[j].Rel })
	ws.linkModules()
	return ws, nil
}

func newModule(root, dir string) *Module {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		rel = dir
	}
	return &Module{Dir: dir, Rel: rel, RequiredProviders: map[string]ProviderReq{}}
}

// ScanModule indexes a single directory.
func ScanModule(dir string) (*Module, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	m := newModule(dir, dir)
	m.Rel = "."
	for _, e := range entries {
		if !e.IsDir() && (strings.HasSuffix(e.Name(), ".tf") || strings.HasSuffix(e.Name(), ".tf.json")) {
			m.Files = append(m.Files, e.Name())
		}
	}
	parseModule(m)
	return m, nil
}

func parseModule(m *Module) {
	sort.Strings(m.Files)
	sort.Strings(m.Tests)
	_, err := os.Stat(filepath.Join(m.Dir, ".terraform"))
	m.Initialized = err == nil
	m.Locked = ReadLockFile(filepath.Join(m.Dir, ".terraform.lock.hcl"))
	parser := hclparse.NewParser()
	for _, name := range m.Files {
		if !strings.HasSuffix(name, ".tf") {
			continue
		}
		path := filepath.Join(m.Dir, name)
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		f, diags := parser.ParseHCL(src, path)
		for _, d := range diags {
			if d.Severity == hcl.DiagError {
				m.Errors = append(m.Errors, formatDiag(d))
			}
		}
		if f == nil {
			continue
		}
		body, ok := f.Body.(*hclsyntax.Body)
		if !ok {
			continue
		}
		for _, b := range body.Blocks {
			indexBlock(m, name, src, b)
		}
	}
	if m.Backend != "" || len(m.ProviderConfigs) > 0 || len(m.Locked) > 0 {
		m.Root = true
	}
}

func formatDiag(d *hcl.Diagnostic) string {
	if d.Subject != nil {
		return fmt.Sprintf("%s:%d: %s: %s", filepath.Base(d.Subject.Filename), d.Subject.Start.Line, d.Summary, d.Detail)
	}
	return d.Summary + ": " + d.Detail
}

func literalString(attr *hclsyntax.Attribute) string {
	if attr == nil {
		return ""
	}
	v, diags := attr.Expr.Value(nil)
	if diags.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
		return ""
	}
	return v.AsString()
}

func exprText(src []byte, attr *hclsyntax.Attribute) string {
	if attr == nil {
		return ""
	}
	r := attr.Expr.Range()
	if r.End.Byte > len(src) || r.Start.Byte >= r.End.Byte {
		return ""
	}
	return strings.Join(strings.Fields(string(src[r.Start.Byte:r.End.Byte])), " ")
}

func indexBlock(m *Module, file string, src []byte, b *hclsyntax.Block) {
	line := b.TypeRange.Start.Line
	end := b.Body.SrcRange.End.Line
	switch b.Type {
	case "resource", "data", "ephemeral":
		if len(b.Labels) < 2 {
			return
		}
		blk := Block{Type: b.Labels[0], Name: b.Labels[1], File: file, Line: line, EndLine: end}
		_, blk.Count = b.Body.Attributes["count"]
		_, blk.ForEach = b.Body.Attributes["for_each"]
		if p, ok := b.Body.Attributes["provider"]; ok {
			blk.Provider = exprText(src, p)
		}
		switch b.Type {
		case "resource":
			m.Resources = append(m.Resources, blk)
		case "data":
			m.DataSources = append(m.DataSources, blk)
		default:
			m.Ephemeral = append(m.Ephemeral, blk)
		}
	case "module":
		if len(b.Labels) < 1 {
			return
		}
		call := ModuleCall{
			Name:    b.Labels[0],
			Source:  literalString(b.Body.Attributes["source"]),
			Version: literalString(b.Body.Attributes["version"]),
			File:    file, Line: line,
		}
		for name := range b.Body.Attributes {
			switch name {
			case "source", "version", "count", "for_each", "providers", "depends_on":
			default:
				call.Args = append(call.Args, name)
			}
		}
		sort.Strings(call.Args)
		m.ModuleCalls = append(m.ModuleCalls, call)
	case "variable":
		if len(b.Labels) < 1 {
			return
		}
		v := Variable{Name: b.Labels[0], File: file, Line: line}
		v.Type = exprText(src, b.Body.Attributes["type"])
		v.Description = literalString(b.Body.Attributes["description"])
		if d, ok := b.Body.Attributes["default"]; ok {
			v.HasDefault = true
			v.Default = exprText(src, d)
		}
		if s, ok := b.Body.Attributes["sensitive"]; ok {
			if val, d := s.Expr.Value(nil); !d.HasErrors() && val.Type() == cty.Bool {
				v.Sensitive = val.True()
			}
		}
		m.Variables = append(m.Variables, v)
	case "output":
		if len(b.Labels) < 1 {
			return
		}
		o := OutputBlock{Name: b.Labels[0], File: file, Line: line}
		o.Description = literalString(b.Body.Attributes["description"])
		if s, ok := b.Body.Attributes["sensitive"]; ok {
			if val, d := s.Expr.Value(nil); !d.HasErrors() && val.Type() == cty.Bool {
				o.Sensitive = val.True()
			}
		}
		m.Outputs = append(m.Outputs, o)
	case "provider":
		if len(b.Labels) < 1 {
			return
		}
		name := b.Labels[0]
		if alias := literalString(b.Body.Attributes["alias"]); alias != "" {
			name += "." + alias
		}
		m.ProviderConfigs = append(m.ProviderConfigs, name)
	case "terraform":
		if rv := literalString(b.Body.Attributes["required_version"]); rv != "" {
			m.RequiredVersion = rv
		}
		for _, inner := range b.Body.Blocks {
			switch inner.Type {
			case "required_providers":
				for name, attr := range inner.Body.Attributes {
					m.RequiredProviders[name] = providerReq(name, attr)
				}
			case "backend":
				if len(inner.Labels) > 0 {
					m.Backend = inner.Labels[0]
				}
			case "cloud":
				m.Backend = "cloud"
			}
		}
	case "locals":
		for name := range b.Body.Attributes {
			m.Locals = append(m.Locals, name)
		}
		sort.Strings(m.Locals)
	case "moved":
		m.Moved++
	case "removed":
		m.Removed++
	case "import":
		m.Imports++
	case "check":
		m.Checks++
	}
}

func providerReq(name string, attr *hclsyntax.Attribute) ProviderReq {
	req := ProviderReq{}
	v, diags := attr.Expr.Value(nil)
	if !diags.HasErrors() && v.IsKnown() && !v.IsNull() {
		switch {
		case v.Type() == cty.String:
			req.Version = v.AsString() // legacy syntax: aws = "~> 3.0"
		case v.Type().IsObjectType() || v.Type().IsMapType():
			for k, val := range v.AsValueMap() {
				if val.IsNull() || !val.IsKnown() || val.Type() != cty.String {
					continue
				}
				switch k {
				case "source":
					req.Source = val.AsString()
				case "version":
					req.Version = val.AsString()
				}
			}
		}
	}
	if req.Source == "" {
		req.Source = impliedSource(name)
	}
	return req
}

// BuiltinProvider is the provider built into Terraform and OpenTofu, with
// terraform_data and terraform_remote_state. It is not in the registry.
const BuiltinProvider = "terraform.io/builtin/terraform"

// impliedSource is the provider source Terraform assumes for a local name
// without one: hashicorp/<name>, except terraform, which is the built-in
// provider (hashicorp/terraform is an unrelated old provider).
func impliedSource(local string) string {
	if local == "terraform" {
		return BuiltinProvider
	}
	return "hashicorp/" + local
}

// linkModules marks local child modules and who uses them.
func (ws *Workspace) linkModules() {
	byDir := map[string]*Module{}
	for _, m := range ws.Modules {
		byDir[m.Dir] = m
	}
	referenced := map[string]bool{}
	for _, m := range ws.Modules {
		for _, call := range m.ModuleCalls {
			if !strings.HasPrefix(call.Source, "./") && !strings.HasPrefix(call.Source, "../") {
				continue
			}
			target := filepath.Clean(filepath.Join(m.Dir, call.Source))
			if child, ok := byDir[target]; ok {
				referenced[target] = true
				child.UsedBy = append(child.UsedBy, m.Rel)
			}
		}
	}
	for _, m := range ws.Modules {
		if !referenced[m.Dir] {
			m.Root = true
		}
	}
}

// Find returns the module for a directory.
func (ws *Workspace) Find(dir string) *Module {
	for _, m := range ws.Modules {
		if m.Dir == dir {
			return m
		}
	}
	return nil
}

// ModuleOf returns the module containing a file.
func (ws *Workspace) ModuleOf(file string) *Module { return ws.Find(filepath.Dir(file)) }

// ProviderFor maps a resource type to the provider source of a module,
// honoring required_providers local names, e.g. aws_s3_bucket -> hashicorp/aws
// and terraform_data -> terraform.io/builtin/terraform.
func (m *Module) ProviderFor(resourceType, explicit string) (local, source string) {
	local = resourceType
	if i := strings.Index(resourceType, "_"); i > 0 {
		local = resourceType[:i]
	}
	if explicit != "" {
		local = strings.SplitN(explicit, ".", 2)[0]
	}
	if req, ok := m.RequiredProviders[local]; ok && req.Source != "" {
		return local, req.Source
	}
	return local, impliedSource(local)
}

// Map renders a compact overview of the workspace, bounded by budget bytes.
func (ws *Workspace) Map(budget int) string {
	var b strings.Builder
	res := 0
	for _, m := range ws.Modules {
		res += len(m.Resources)
	}
	fmt.Fprintf(&b, "%s, %s.\n", plural(len(ws.Modules), "Terraform module"), plural(res, "resource"))
	for _, m := range ws.Modules {
		if budget > 0 && b.Len() > budget {
			fmt.Fprintf(&b, "[map truncated; use tf_map for details]\n")
			break
		}
		kind := "child module"
		if m.Root {
			kind = "root module"
		}
		fmt.Fprintf(&b, "- %s (%s", displayRel(m.Rel), kind)
		if m.Backend != "" {
			fmt.Fprintf(&b, ", backend %s", m.Backend)
		}
		if len(m.UsedBy) > 0 {
			fmt.Fprintf(&b, ", used by %s", strings.Join(m.UsedBy, ", "))
		}
		if !m.Initialized && m.Root {
			b.WriteString(", not initialized")
		}
		b.WriteString(")\n")
		if len(m.RequiredProviders) > 0 {
			var ps []string
			for name, req := range m.RequiredProviders {
				s := name + " " + req.Source
				if req.Version != "" {
					s += " " + req.Version
				}
				if v := m.lockedVersion(req.Source); v != "" {
					s += " (locked " + v + ")"
				}
				ps = append(ps, s)
			}
			sort.Strings(ps)
			fmt.Fprintf(&b, "  providers: %s\n", strings.Join(ps, "; "))
		}
		if len(m.ModuleCalls) > 0 {
			var cs []string
			for _, c := range m.ModuleCalls {
				s := c.Name + " = " + c.Source
				if c.Version != "" {
					s += "@" + c.Version
				}
				cs = append(cs, s)
			}
			fmt.Fprintf(&b, "  modules: %s\n", strings.Join(cs, ", "))
		}
		if len(m.Resources) > 0 {
			fmt.Fprintf(&b, "  resources: %s\n", joinLimited(blockAddrs(m.Resources), 30))
		}
		if len(m.DataSources) > 0 {
			fmt.Fprintf(&b, "  data: %s\n", joinLimited(blockAddrs(m.DataSources), 15))
		}
		if len(m.Variables) > 0 {
			var vs []string
			for _, v := range m.Variables {
				vs = append(vs, v.Name)
			}
			fmt.Fprintf(&b, "  variables: %s\n", joinLimited(vs, 25))
		}
		if len(m.Outputs) > 0 {
			var os []string
			for _, o := range m.Outputs {
				os = append(os, o.Name)
			}
			fmt.Fprintf(&b, "  outputs: %s\n", joinLimited(os, 20))
		}
		if len(m.Tests) > 0 {
			fmt.Fprintf(&b, "  tests: %s\n", joinLimited(m.Tests, 10))
		}
		if len(m.Errors) > 0 {
			fmt.Fprintf(&b, "  parse errors: %s\n", joinLimited(m.Errors, 3))
		}
	}
	return b.String()
}

func (m *Module) lockedVersion(source string) string {
	for addr, v := range m.Locked {
		if strings.HasSuffix(addr, "/"+source) || addr == source {
			return v
		}
	}
	return ""
}

func displayRel(rel string) string {
	if rel == "." {
		return ". (project root)"
	}
	return rel
}

func blockAddrs(bs []Block) []string {
	out := make([]string, 0, len(bs))
	for _, b := range bs {
		a := b.Address()
		if b.Count {
			a += "[count]"
		} else if b.ForEach {
			a += "[for_each]"
		}
		out = append(out, a)
	}
	return out
}

func joinLimited(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:n], ", ") + fmt.Sprintf(" and %d more", len(items)-n)
}

// ReadLockFile returns provider address to version from .terraform.lock.hcl.
func ReadLockFile(path string) map[string]string {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	f, diags := hclparse.NewParser().ParseHCL(src, path)
	if diags.HasErrors() || f == nil {
		return nil
	}
	body, ok := f.Body.(*hclsyntax.Body)
	if !ok {
		return nil
	}
	out := map[string]string{}
	for _, b := range body.Blocks {
		if b.Type != "provider" || len(b.Labels) == 0 {
			continue
		}
		out[b.Labels[0]] = literalString(b.Body.Attributes["version"])
	}
	return out
}
