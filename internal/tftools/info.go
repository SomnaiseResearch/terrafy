package tftools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// MapTool shows the workspace structure.
type MapTool struct{ E *Engine }

func (MapTool) Name() string { return "tf_map" }
func (MapTool) Description() string {
	return "Map the Terraform workspace: every module with providers and locked versions, module calls, resources, data sources, " +
		"variables, outputs and tests. With dir, show one module in detail with file:line positions. Start here before changing code."
}
func (MapTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module directory for details; omit for the whole workspace"}},"additionalProperties":false}`)
}
func (MapTool) Kind() tools.Kind   { return tools.KindRead }
func (MapTool) ParallelSafe() bool { return true }
func (t MapTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	return tools.Action{Tool: "tf_map", Kind: tools.KindRead, Risk: tools.RiskSafe, Summary: "Map the Terraform workspace"}, nil
}

func (t MapTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir string `json:"dir"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	t.E.Invalidate()
	ws := t.E.Workspace()
	if in.Dir == "" {
		if len(ws.Modules) == 0 {
			return &tools.Result{Content: "No Terraform files in this project yet.", Summary: "no modules"}
		}
		return &tools.Result{Content: ws.Map(0), Summary: plural(len(ws.Modules), "module")}
	}
	_, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	return &tools.Result{Content: moduleDetail(m), Summary: "module " + m.Rel}
}

func moduleDetail(m *terraform.Module) string {
	var b strings.Builder
	kind := "child module"
	if m.Root {
		kind = "root module"
	}
	fmt.Fprintf(&b, "Module %s (%s, initialized: %v)\nFiles: %s\n", m.Rel, kind, m.Initialized, strings.Join(m.Files, ", "))
	if m.RequiredVersion != "" {
		fmt.Fprintf(&b, "required_version: %s\n", m.RequiredVersion)
	}
	if m.Backend != "" {
		fmt.Fprintf(&b, "backend: %s\n", m.Backend)
	}
	names := make([]string, 0, len(m.RequiredProviders))
	for n := range m.RequiredProviders {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		r := m.RequiredProviders[n]
		fmt.Fprintf(&b, "provider %s: %s %s\n", n, r.Source, r.Version)
	}
	for addr, v := range m.Locked {
		fmt.Fprintf(&b, "locked %s = %s\n", addr, v)
	}
	if len(m.ProviderConfigs) > 0 {
		fmt.Fprintf(&b, "provider blocks: %s\n", strings.Join(m.ProviderConfigs, ", "))
	}
	for _, c := range m.ModuleCalls {
		fmt.Fprintf(&b, "module.%s  source=%s version=%s  (%s:%d)\n", c.Name, c.Source, c.Version, c.File, c.Line)
	}
	for _, r := range m.Resources {
		meta := ""
		if r.Count {
			meta = " count"
		} else if r.ForEach {
			meta = " for_each"
		}
		fmt.Fprintf(&b, "resource %s%s  (%s:%d-%d)\n", r.Address(), meta, r.File, r.Line, r.EndLine)
	}
	for _, r := range m.DataSources {
		fmt.Fprintf(&b, "data.%s  (%s:%d)\n", r.Address(), r.File, r.Line)
	}
	for _, r := range m.Ephemeral {
		fmt.Fprintf(&b, "ephemeral.%s  (%s:%d)\n", r.Address(), r.File, r.Line)
	}
	for _, v := range m.Variables {
		def := "required"
		if v.HasDefault {
			def = "has default"
		}
		sens := ""
		if v.Sensitive {
			sens = ", sensitive"
		}
		fmt.Fprintf(&b, "var.%s: %s (%s%s)  %s  (%s:%d)\n", v.Name, orAny(v.Type), def, sens, v.Description, v.File, v.Line)
	}
	for _, o := range m.Outputs {
		fmt.Fprintf(&b, "output.%s  %s  (%s:%d)\n", o.Name, o.Description, o.File, o.Line)
	}
	if len(m.Locals) > 0 {
		fmt.Fprintf(&b, "locals: %s\n", strings.Join(m.Locals, ", "))
	}
	if m.Moved+m.Removed+m.Imports+m.Checks > 0 {
		fmt.Fprintf(&b, "moved: %d, removed: %d, import: %d, check: %d\n", m.Moved, m.Removed, m.Imports, m.Checks)
	}
	if len(m.Tests) > 0 {
		fmt.Fprintf(&b, "tests: %s\n", strings.Join(m.Tests, ", "))
	}
	for _, e := range m.Errors {
		fmt.Fprintf(&b, "parse error: %s\n", e)
	}
	return b.String()
}

func orAny(s string) string {
	if s == "" {
		return "any"
	}
	return s
}

// SchemaTool looks up exact provider schemas.
type SchemaTool struct{ E *Engine }

func (SchemaTool) Name() string { return "tf_schema" }
func (SchemaTool) Description() string {
	return "Look up the exact schema of a resource, data source, ephemeral resource or provider: every argument with type, " +
		"required or optional, nested blocks with cardinality, deprecations and descriptions. It uses the provider version the " +
		"module locks (or the newest version matching its constraint). Call it before writing a resource you have not checked in " +
		"this session; guessing argument names is the most common cause of broken Terraform. Pass every type you need in types to " +
		"look them up in one call."
}
func (SchemaTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"type":{"type":"string","description":"e.g. aws_s3_bucket, azurerm_storage_account, google_compute_instance; for kind=provider the provider name, e.g. aws"},
"types":{"type":"array","items":{"type":"string"},"description":"Several types of the same kind in one call, e.g. [\"aws_s3_bucket\", \"aws_s3_bucket_versioning\"] (instead of type)"},
"kind":{"type":"string","enum":["resource","data","ephemeral","provider"],"description":"default resource"},
"dir":{"type":"string","description":"Module directory whose provider version to use (default: working directory)"},
"provider":{"type":"string","description":"Provider source when it is not derivable, e.g. hashicorp/aws or integrations/github"},
"version":{"type":"string","description":"Version constraint when the module does not pin one"},
"computed":{"type":"boolean","description":"Also list read-only attributes (outputs of the resource)"}},
"additionalProperties":false}`)
}
func (SchemaTool) Kind() tools.Kind   { return tools.KindNetwork }
func (SchemaTool) ParallelSafe() bool { return true }

type schemaInput struct {
	Type     string   `json:"type"`
	Types    []string `json:"types"`
	Kind     string   `json:"kind"`
	Dir      string   `json:"dir"`
	Provider string   `json:"provider"`
	Version  string   `json:"version"`
	Computed bool     `json:"computed"`
}

func (t SchemaTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in schemaInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	what := in.Type
	if len(in.Types) > 0 {
		what = strings.Join(in.Types, ", ")
	}
	a := tools.Action{Tool: "tf_schema", Kind: tools.KindNetwork, Risk: tools.RiskSafe, Summary: "Schema of " + what, Target: "registry.terraform.io"}
	// Reading a schema runs the provider's binary. HashiCorp's providers
	// and those the module declares are what terraform validate runs
	// anyway; any other provider the model names is a program from the
	// public registry.
	if in.Provider != "" && !t.declaredOrOfficial(env, in.Dir, in.Provider) {
		a.Risk = tools.RiskNormal
		a.Reasons = append(a.Reasons, "downloads and runs the provider "+in.Provider+", which the module does not declare, to read its schema")
	}
	return a, nil
}

// declaredOrOfficial reports whether a provider is HashiCorp's or one the
// module in dir requires.
func (t SchemaTool) declaredOrOfficial(env *tools.Env, dir, provider string) bool {
	if ns, _ := terraform.SplitSource(provider); ns == "hashicorp" {
		return true
	}
	if dir == "" {
		dir = "."
	}
	_, m, err := t.E.ModuleDir(env, dir)
	if err != nil {
		return false
	}
	for _, req := range m.RequiredProviders {
		if terraform.FullAddress(req.Source) == terraform.FullAddress(provider) {
			return true
		}
	}
	return false
}

func (t SchemaTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in schemaInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	if len(in.Types) == 0 {
		if in.Type == "" && in.Kind == "provider" {
			// The provider's own configuration: name it after the provider.
			if in.Provider != "" {
				_, in.Type = terraform.SplitSource(in.Provider)
			} else if _, m, err := t.E.ModuleDir(env, in.Dir); err == nil {
				if src := mainProvider(m); src != "" {
					_, in.Type = terraform.SplitSource(src)
				}
			}
		}
		if in.Type == "" {
			return tools.Errorf("give type or types")
		}
		return t.one(ctx, env, in)
	}
	// Several types: one result, each schema in turn; a missing type does
	// not hide the others.
	var parts, names []string
	failed := 0
	for _, typ := range in.Types {
		one := in
		one.Type, one.Types = typ, nil
		r := t.one(ctx, env, one)
		if r.IsError {
			failed++
		}
		parts = append(parts, r.Content)
		names = append(names, typ)
	}
	return &tools.Result{
		Content: env.Limit(strings.Join(parts, "\n\n")),
		IsError: failed == len(in.Types),
		Summary: fmt.Sprintf("%d schemas: %s", len(in.Types), strings.Join(names, ", ")),
	}
}

func (t SchemaTool) one(ctx context.Context, env *tools.Env, in schemaInput) *tools.Result {
	kind := in.Kind
	if kind == "" {
		kind = "resource"
	}
	progress := func(s string) {
		if env.Emit != nil {
			env.Emit(tools.Progress{CallID: env.CallID, Text: s})
		}
	}
	var loaded map[string]terraform.Loaded
	var err error
	source := in.Provider
	if source == "" {
		// Derive the provider from the module (honors required_providers).
		dir := in.Dir
		if dir == "" {
			dir = "."
		}
		if _, m, merr := t.E.ModuleDir(env, dir); merr == nil {
			typ := in.Type
			if kind == "provider" {
				typ = in.Type + "_x"
			}
			_, source = m.ProviderFor(typ, "")
			if in.Version == "" {
				loaded, err = t.E.Schemas.Load(ctx, m, true, progress)
			}
		}
	}
	if source == "" {
		_, source = (&terraform.Module{}).ProviderFor(in.Type+"_x", "")
		if kind != "provider" {
			_, source = (&terraform.Module{}).ProviderFor(in.Type, "")
		}
	}
	if _, ok := loaded[terraform.FullAddress(source)]; !ok {
		l, lerr := t.E.Schemas.LoadProvider(ctx, source, in.Version, progress)
		if lerr != nil {
			if err != nil {
				lerr = fmt.Errorf("%v; %v", err, lerr)
			}
			return tools.Errorf("could not load the schema of %s: %v", source, lerr)
		}
		loaded = map[string]terraform.Loaded{l.Address: l}
	}
	res, found := terraform.Find(loaded, kind, in.Type)
	if !found {
		msg := fmt.Sprintf("%s %q does not exist in %s.", kind, in.Type, source)
		if len(res.Suggestions) > 0 {
			msg += " Similar: " + strings.Join(res.Suggestions, ", ")
		}
		return tools.Errorf("%s", msg)
	}
	text := terraform.RenderSchema(res, terraform.RenderOptions{Computed: in.Computed})
	text += fmt.Sprintf("\n(Schema of %s %s.%s)", strings.TrimPrefix(res.Provider, "registry.terraform.io/"), res.Version, schemaReuse)
	return &tools.Result{Content: env.Limit(text), Summary: fmt.Sprintf("%s %s (%s %s)", kind, in.Type, strings.TrimPrefix(res.Provider, "registry.terraform.io/"), res.Version)}
}

// schemaReuse tells the agent not to fetch a schema again; people who run
// terrafy schema get the schema without it (UserSchema).
const schemaReuse = " It stays valid for this session, also after tf_init with the same constraint, so there is no need to fetch it again."

// UserSchema is a schema lookup without the note meant for the agent.
func UserSchema(text string) string {
	return strings.ReplaceAll(text, schemaReuse, "")
}

// DocsTool reads provider documentation from the registry.
type DocsTool struct{ E *Engine }

func (DocsTool) Name() string { return "tf_docs" }
func (DocsTool) Description() string {
	return "Read the registry documentation of a resource, data source, ephemeral resource, function, guide or the provider's own " +
		"configuration (kind provider) for the provider version the module uses: example usage, argument reference, attribute " +
		"reference and import syntax. An unknown guide returns the list of guides. Use it for semantics, constraints between " +
		"arguments and examples; use tf_schema for the exact argument list."
}
func (DocsTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"type":{"type":"string","description":"e.g. aws_s3_bucket_versioning; for guides the guide slug; for kind provider the provider name (aws)"},
"kind":{"type":"string","enum":["resource","data","ephemeral","function","guide","provider"],"description":"default resource"},
"provider":{"type":"string","description":"Provider source, e.g. hashicorp/aws (derived from the type when omitted)"},
"version":{"type":"string","description":"Exact provider version (default: locked version of the module, else latest)"},
"dir":{"type":"string","description":"Module directory whose locked version to use"},
"section":{"type":"string","enum":["all","example","arguments","attributes","import"],"description":"default all"},
"match":{"type":"string","description":"Only the passages that mention this text (case-insensitive), such as an argument or block name, with the lines around them"}},
"required":["type"],"additionalProperties":false}`)
}
func (DocsTool) Kind() tools.Kind   { return tools.KindNetwork }
func (DocsTool) ParallelSafe() bool { return true }
func (t DocsTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Type string `json:"type"`
	}
	_ = tools.Decode(input, &in)
	return tools.Action{Tool: "tf_docs", Kind: tools.KindNetwork, Risk: tools.RiskSafe, Summary: "Docs for " + in.Type, Target: "registry.terraform.io"}, nil
}

func (t DocsTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Type     string `json:"type"`
		Kind     string `json:"kind"`
		Provider string `json:"provider"`
		Version  string `json:"version"`
		Dir      string `json:"dir"`
		Section  string `json:"section"`
		Match    string `json:"match"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	category := map[string]string{"": "resources", "resource": "resources", "data": "data-sources", "ephemeral": "ephemeral-resources",
		"function": "functions", "guide": "guides", "provider": "overview"}[in.Kind]
	if category == "" {
		category = "resources"
	}
	source := in.Provider
	version := in.Version
	dir := in.Dir
	if dir == "" {
		dir = "."
	}
	_, m, merr := t.E.ModuleDir(env, dir)
	if merr != nil {
		m = &terraform.Module{}
	}
	if source == "" {
		switch category {
		case "guides":
			// A guide slug says nothing about its provider: use the
			// module's cloud provider.
			source = mainProvider(m)
			if source == "" {
				return tools.Errorf("give provider for a guide, for example hashicorp/azurerm")
			}
		case "overview":
			_, source = m.ProviderFor(in.Type+"_x", "")
		default:
			_, source = m.ProviderFor(in.Type, "")
		}
	}
	if terraform.IsBuiltinProvider(source) {
		return builtinDocs(in.Type, category)
	}
	if version == "" {
		for addr, v := range m.Locked {
			if strings.EqualFold(addr, terraform.FullAddress(source)) {
				version = v
			}
		}
	}
	if version == "" {
		// No lock file yet: the module's constraint (~> 5.0) picks the
		// newest matching version, as init would.
		for _, req := range m.RequiredProviders {
			if strings.EqualFold(terraform.FullAddress(req.Source), terraform.FullAddress(source)) && req.Version != "" {
				version = req.Version
			}
		}
	}
	slug := in.Type
	switch category {
	case "overview":
		slug = "index"
	case "guides", "functions":
	default:
		if i := strings.Index(slug, "_"); i > 0 {
			slug = slug[i+1:]
		}
	}
	doc, err := t.E.Registry.Doc(ctx, source, version, category, slug)
	var notFound *terraform.DocNotFoundError
	if errors.As(err, &notFound) {
		switch category {
		case "resources", "data-sources":
			// A data source asked for as a resource, or the other way round.
			other := map[string]string{"resources": "data-sources", "data-sources": "resources"}[category]
			if d, oerr := t.E.Registry.Doc(ctx, source, version, other, slug); oerr == nil {
				doc, err, category = d, nil, other
			}
		case "guides":
			if slugs, lerr := t.E.Registry.DocSlugs(ctx, source, version, "guides"); lerr == nil && len(slugs) > 0 {
				return tools.Errorf("%v. Guides of %s: %s", err, notFound.Provider, strings.Join(slugs, ", "))
			}
		}
	}
	var noProvider *terraform.ProviderNotFoundError
	what, typed := map[string]string{"resources": "resource type", "data-sources": "data source", "ephemeral-resources": "ephemeral resource",
		"functions": "function", "overview": "provider"}[category]
	if errors.As(err, &noProvider) && in.Provider == "" && typed {
		// The provider came from the type's prefix: the type is unknown.
		return tools.Errorf("no %s %s exists: %v. Check the name, or give the provider's source when it is not a HashiCorp provider, for example integrations/github.", what, in.Type, err)
	}
	if err != nil {
		return tools.Errorf("%v", err)
	}
	content := terraform.StripFrontMatter(doc.Content)
	if in.Section != "" && in.Section != "all" {
		secs := terraform.Sections(content)
		want := map[string][]string{
			"example":    {"example usage"},
			"arguments":  {"argument reference", "arguments reference"},
			"attributes": {"attribute reference", "attributes reference"},
			"import":     {"import"},
		}[in.Section]
		var parts []string
		for _, w := range want {
			if s, ok := secs[w]; ok {
				parts = append(parts, s)
			}
		}
		if len(parts) > 0 {
			content = strings.Join(parts, "\n\n")
		}
	}
	header := fmt.Sprintf("%s %s (%s %s)\n%s\n\n", strings.TrimSuffix(category, "s"), in.Type, doc.Provider, doc.Version, doc.URL)
	summary := fmt.Sprintf("docs %s (%s %s)", in.Type, doc.Provider, doc.Version)
	if in.Match != "" {
		found := terraform.DocMatches(content, in.Match, 3, 10)
		if found == "" {
			return &tools.Result{Content: header + fmt.Sprintf("Nothing on this page mentions %q.", in.Match), Summary: summary + ": no match"}
		}
		return &tools.Result{Content: env.Limit(header + found), Summary: summary + ": " + in.Match}
	}
	// A page longer than the output limit would be cut in the middle, where
	// the argument reference usually is: give an outline to search instead.
	if limit := env.OutputLimit; (limit <= 0 && len(content) > 30000) || (limit > 0 && len(content) > limit) {
		return &tools.Result{Content: env.Limit(header + terraform.DocOutline(content, 6000)), Summary: summary + " (outline)"}
	}
	return &tools.Result{Content: env.Limit(header + content), Summary: summary}
}

// builtinDocPages are Terraform's pages for the types of its built-in
// provider, which the registry does not document.
var builtinDocPages = map[string]string{
	"terraform_data":         "https://developer.hashicorp.com/terraform/language/resources/terraform-data",
	"terraform_remote_state": "https://developer.hashicorp.com/terraform/language/state/remote-state-data",
}

// builtinDocs answers a documentation request for the provider built into
// Terraform with Terraform's own pages.
func builtinDocs(typ, category string) *tools.Result {
	if url, ok := builtinDocPages[typ]; ok && category != "overview" {
		return &tools.Result{
			Content: fmt.Sprintf("%s is built into Terraform (provider %s), so the provider registry has no page for it. Terraform documents it here:\n%s\n", typ, terraform.BuiltinProvider, url),
			Summary: "docs " + typ + " (built into Terraform)",
		}
	}
	var pages strings.Builder
	for _, name := range slices.Sorted(maps.Keys(builtinDocPages)) {
		fmt.Fprintf(&pages, "%s: %s\n", name, builtinDocPages[name])
	}
	if category == "overview" {
		return &tools.Result{
			Content: fmt.Sprintf("The terraform provider is built into Terraform (%s), so the provider registry has no page for it. Terraform documents its types here:\n%s", terraform.BuiltinProvider, pages.String()),
			Summary: "docs " + typ + " (built into Terraform)",
		}
	}
	return tools.Errorf("%s is not a type of the provider built into Terraform (%s). Its types, with Terraform's documentation:\n%s", typ, terraform.BuiltinProvider, pages.String())
}

// RegistryTool searches modules and shows module interfaces.
type RegistryTool struct{ E *Engine }

func (RegistryTool) Name() string { return "tf_registry" }
func (RegistryTool) Description() string {
	return "Search the public Terraform Registry for modules (query), show one module's inputs, outputs and provider requirements " +
		"(module = namespace/name/provider, optional version), or list a provider's current versions (provider_versions = hashicorp/aws) " +
		"before you pin it. Prefer verified and widely used modules, and pin their versions."
}
func (RegistryTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"query":{"type":"string","description":"Search words, e.g. vpc, eks, storage account"},
"provider":{"type":"string","description":"Filter: aws, azurerm, google, ..."},
"module":{"type":"string","description":"namespace/name/provider, e.g. terraform-aws-modules/vpc/aws"},
"provider_versions":{"type":"string","description":"A provider source, e.g. hashicorp/aws or azurerm: its latest version and the latest of each major version"},
"version":{"type":"string"}},"additionalProperties":false}`)
}
func (RegistryTool) Kind() tools.Kind   { return tools.KindNetwork }
func (RegistryTool) ParallelSafe() bool { return true }
func (t RegistryTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	return tools.Action{Tool: "tf_registry", Kind: tools.KindNetwork, Risk: tools.RiskSafe, Summary: "Search the Terraform Registry", Target: "registry.terraform.io"}, nil
}

func (t RegistryTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Query            string `json:"query"`
		Provider         string `json:"provider"`
		Module           string `json:"module"`
		ProviderVersions string `json:"provider_versions"`
		Version          string `json:"version"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if in.ProviderVersions != "" {
		ns, name := terraform.SplitSource(in.ProviderVersions)
		vs, err := t.E.Registry.ProviderVersions(ctx, ns, name)
		if err != nil {
			return tools.Errorf("%v", err)
		}
		text := providerVersionsText(ns+"/"+name, vs)
		return &tools.Result{Content: text, Summary: firstLineOf(text)}
	}
	if in.Module != "" {
		parts := strings.Split(in.Module, "/")
		if len(parts) != 3 {
			return tools.Errorf("module must be namespace/name/provider")
		}
		mi, err := t.E.Registry.Module(ctx, parts[0], parts[1], parts[2], in.Version)
		if err != nil {
			return tools.Errorf("%v", err)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "module %s version %s\nsource: %s\nuse: source = %q, version = %q\n", mi.ID, mi.Version, mi.Source, in.Module, mi.Version)
		if len(mi.Provider) > 0 {
			fmt.Fprintf(&b, "providers: %s\n", strings.Join(mi.Provider, "; "))
		}
		b.WriteString("\ninputs:\n")
		sort.SliceStable(mi.Inputs, func(i, j int) bool { return mi.Inputs[i].Required && !mi.Inputs[j].Required })
		for _, i := range mi.Inputs {
			req := "optional"
			if i.Required {
				req = "REQUIRED"
			}
			fmt.Fprintf(&b, "  %s (%s, %s) %s\n", i.Name, i.Type, req, short(i.Description, 140))
		}
		b.WriteString("outputs:\n")
		for _, o := range mi.Outputs {
			fmt.Fprintf(&b, "  %s  %s\n", o.Name, short(o.Description, 120))
		}
		return &tools.Result{Content: env.Limit(b.String()), Summary: "module " + mi.ID}
	}
	if in.Query == "" {
		return tools.Errorf("give a query or a module")
	}
	hits, err := t.E.Registry.SearchModules(ctx, in.Query, in.Provider, 12)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if len(hits) == 0 {
		return &tools.Result{Content: "No modules found.", Summary: "no modules"}
	}
	var b strings.Builder
	for _, h := range hits {
		v := ""
		if h.Verified {
			v = " [verified]"
		}
		fmt.Fprintf(&b, "%s/%s/%s %s%s  downloads %d\n  %s\n", h.Namespace, h.Name, h.Provider, h.Version, v, h.Downloads, short(h.Description, 160))
	}
	return &tools.Result{Content: b.String(), Summary: fmt.Sprintf("%d modules", len(hits))}
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n-3] + "..."
	}
	return s
}

// providerVersionsText names the latest stable version and the latest of
// each major version, newest first, with the constraint to pin.
func providerVersionsText(source string, vs []terraform.ProviderVersion) string {
	var stable []string
	for _, v := range vs {
		if !strings.Contains(v.Version, "-") {
			stable = append(stable, v.Version)
		}
	}
	if len(stable) == 0 {
		return source + ": no stable versions published."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: latest %s.", source, stable[0])
	majors := map[string]bool{}
	var perMajor []string
	for _, v := range stable {
		major := strings.SplitN(v, ".", 2)[0]
		if majors[major] {
			continue
		}
		majors[major] = true
		perMajor = append(perMajor, v)
		if len(perMajor) == 4 {
			break
		}
	}
	fmt.Fprintf(&b, " Latest per major version: %s.\n", strings.Join(perMajor, ", "))
	parts := strings.SplitN(stable[0], ".", 3)
	if len(parts) >= 2 {
		fmt.Fprintf(&b, "For new code pin version = \"~> %s.%s\" (or \"~> %s.0\" to take every %s.x release). Upgrading an existing major version is a migration: read the upgrade guide first (provider-upgrade skill).", parts[0], parts[1], parts[0], parts[0])
	}
	return b.String()
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// mainProvider returns the module's cloud provider source (aws, azurerm,
// google first), for documentation lookups that do not name one.
func mainProvider(m *terraform.Module) string {
	for _, name := range []string{"aws", "azurerm", "google", "google-beta", "azuread", "kubernetes", "helm"} {
		if req, ok := m.RequiredProviders[name]; ok {
			if req.Source != "" {
				return req.Source
			}
			return "hashicorp/" + name
		}
	}
	for _, req := range m.RequiredProviders {
		if req.Source != "" {
			return req.Source
		}
	}
	return ""
}

// plural writes a count with its noun: 1 module, 2 modules.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
