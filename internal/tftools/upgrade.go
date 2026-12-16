package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"strings"

	goversion "github.com/hashicorp/go-version"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
	"github.com/SomnaiseResearch/terrafy/internal/upgrade"
)

// UpgradeTool reports what upgrading a provider breaks in a module, before
// anything changes.
type UpgradeTool struct{ E *Engine }

func (UpgradeTool) Name() string { return "tf_upgrade" }
func (UpgradeTool) Description() string {
	return "Check what upgrading a provider breaks before changing anything, in every module that uses it (or in dir). Each module is " +
		"checked against the schema of the provider version it uses and of the target version: resource types or arguments the target " +
		"removed, arguments it now requires, new deprecations, and the deprecations the module has already (replace them while " +
		"upgrading). The provider's changelog between the versions adds what the schema does not show: every breaking change, and the " +
		"notes, bug fixes and enhancements that name a type the modules use. Use it first when asked to upgrade a provider; then raise " +
		"the version constraint, run tf_init with upgrade, fix every listed change (read the upgrade guide with tf_docs), and run tf_check."
}
func (UpgradeTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"provider":{"type":"string","description":"Provider to upgrade: its local name (aws), namespace/name (hashicorp/aws) or full address"},
"to":{"type":"string","description":"Target version: latest (default), a major version (6), a minor version (6.2), an exact version (6.2.1) or a constraint (~> 6.0)"},
"dir":{"type":"string","description":"Module directory; default every module that uses the provider"}},"required":["provider"],"additionalProperties":false}`)
}
func (UpgradeTool) Kind() tools.Kind { return tools.KindRead }
func (t UpgradeTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Provider string `json:"provider"`
		To       string `json:"to"`
	}
	_ = json.Unmarshal(input, &in)
	to := in.To
	if to == "" {
		to = "latest"
	}
	return tools.Action{Tool: "tf_upgrade", Kind: tools.KindRead, Risk: tools.RiskSafe,
		Summary: fmt.Sprintf("Check an upgrade of %s to %s", in.Provider, to)}, nil
}

func (t UpgradeTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Provider string `json:"provider"`
		To       string `json:"to"`
		Dir      string `json:"dir"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	constraint, err := upgrade.Constraint(in.To)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("terraform is not installed: the target version's schema comes from terraform providers schema")
	}
	// Without dir: every module that uses the provider, so a project of
	// several environments and shared modules is checked in one go.
	var modules []*terraform.Module
	if in.Dir != "" {
		_, m, err := t.E.ModuleDir(env, in.Dir)
		if err != nil {
			return tools.Errorf("%v", err)
		}
		modules = append(modules, m)
	} else {
		for _, m := range t.E.Workspace().Modules {
			if usesProvider(m, in.Provider) {
				modules = append(modules, m)
			}
		}
		if len(modules) == 0 {
			_, m, err := t.E.ModuleDir(env, "")
			if err != nil {
				return tools.Errorf("%v", err)
			}
			modules = append(modules, m)
		}
	}
	source := providerSource(modules[0], in.Provider)
	if source == "" {
		return tools.Errorf("no provider named %q", in.Provider)
	}
	progress := func(s string) {
		if env.Emit != nil {
			env.Emit(tools.Progress{CallID: env.CallID, Text: s})
		}
	}
	addr := terraform.FullAddress(source)
	target, err := t.E.Schemas.LoadProvider(ctx, source, constraint, progress)
	if err != nil {
		return tools.Errorf("could not load %s %s: %v", source, in.To, err)
	}
	var reports []*upgrade.Report
	types := map[string]bool{}
	lowest := ""
	for _, m := range modules {
		current := t.E.SchemasFor(ctx, m)
		var currentErr error
		if _, ok := current[addr]; !ok {
			// Not initialized and not cached: load the version the module's
			// constraint picks today, so the report compares two versions.
			l, err := t.E.Schemas.LoadProvider(ctx, source, moduleConstraint(m, addr), progress)
			if err == nil {
				current = maps.Clone(current)
				if current == nil {
					current = map[string]terraform.Loaded{}
				}
				current[addr] = l
			}
			currentErr = err
		}
		r, err := upgrade.Compare(m, os.ReadFile, current, target)
		if err != nil {
			return tools.Errorf("%v", err)
		}
		if r.From == "" && currentErr != nil {
			r.Note = "The version the module uses now could not be loaded, so every problem the target reports is listed: " + firstLineOf(currentErr.Error())
		}
		if r.MajorChange() || r.From == "" {
			r.Guide = t.guide(ctx, source, target.Version)
		}
		if r.From != "" && (lowest == "" || versionLess(r.From, lowest)) {
			lowest = r.From
		}
		local := providerLocalName(m, addr)
		for _, b := range append(append([]terraform.Block{}, m.Resources...), m.DataSources...) {
			if strings.HasPrefix(b.Type, local+"_") {
				types[b.Type] = true
			}
		}
		reports = append(reports, r)
	}
	// What the provider's changelog says between the versions about the
	// types the modules use: behavior the schema does not show.
	var cl *upgrade.Changelog
	if lowest != "" && lowest != target.Version {
		cl = t.changelog(ctx, source, lowest, target.Version, types)
	}
	var b strings.Builder
	breaking, deprecated := 0, 0
	for i, r := range reports {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(r.Text())
		breaking += r.Breaking()
		deprecated += len(r.Changes) - r.Breaking() + len(r.Existing)
	}
	if cl != nil {
		reports[0].Changelog = cl
		b.WriteString("\n" + cl.Text(15))
	}
	name := strings.TrimPrefix(target.Address, "registry.terraform.io/")
	from := lowest
	if from == "" {
		from = "?"
	}
	summary := fmt.Sprintf("%s %s → %s: %d to change, %d deprecated", name, from, target.Version, breaking, deprecated)
	shown, _ := textsafe.Reveal(textsafe.StripHidden(b.String()))
	return &tools.Result{Content: env.Limit(shown), Summary: summary, Display: reports[0]}
}

// changelog reads the provider's CHANGELOG.md at the target's tag from its
// repository and keeps what concerns the upgrade.
func (t UpgradeTool) changelog(ctx context.Context, source, from, to string, types map[string]bool) *upgrade.Changelog {
	if t.E.Registry == nil {
		return nil
	}
	repo, err := t.E.Registry.ProviderRepo(ctx, source)
	if err != nil || !strings.HasPrefix(repo, "https://github.com/") {
		return nil
	}
	raw := strings.Replace(repo, "https://github.com/", "https://raw.githubusercontent.com/", 1)
	data, err := fetchURL(ctx, raw+"/v"+to+"/CHANGELOG.md")
	if err != nil {
		return nil
	}
	cl := upgrade.ParseChangelog(string(data), from, to, types)
	if cl.Versions == 0 {
		return nil
	}
	return &cl
}

// usesProvider says whether a module declares the provider or has
// resources of it.
func usesProvider(m *terraform.Module, name string) bool {
	addr := terraform.FullAddress(providerSource(m, name))
	for local, req := range m.RequiredProviders {
		src := req.Source
		if src == "" {
			src = local
		}
		if strings.EqualFold(terraform.FullAddress(src), addr) {
			return true
		}
	}
	local := providerLocalName(m, addr)
	for _, b := range append(append([]terraform.Block{}, m.Resources...), m.DataSources...) {
		if strings.HasPrefix(b.Type, local+"_") {
			return true
		}
	}
	return false
}

// providerLocalName is the local name a module gives a provider address:
// aws for hashicorp/aws unless required_providers says otherwise.
func providerLocalName(m *terraform.Module, addr string) string {
	for local, req := range m.RequiredProviders {
		if req.Source != "" && strings.EqualFold(terraform.FullAddress(req.Source), addr) {
			return local
		}
	}
	return addr[strings.LastIndex(addr, "/")+1:]
}

func versionLess(a, b string) bool {
	va, err1 := goversion.NewVersion(a)
	vb, err2 := goversion.NewVersion(b)
	return err1 == nil && err2 == nil && va.LessThan(vb)
}

// guide finds the provider's upgrade guide for the major version of
// version in the registry's guide pages.
func (t UpgradeTool) guide(ctx context.Context, source, version string) string {
	v, err := goversion.NewVersion(version)
	if err != nil || t.E.Registry == nil {
		return ""
	}
	slugs, err := t.E.Registry.DocSlugs(ctx, source, version, "guides")
	if err != nil {
		return ""
	}
	slug := upgrade.GuideSlug(slugs, v.Segments()[0])
	if slug == "" {
		return ""
	}
	doc, err := t.E.Registry.Doc(ctx, source, version, "guides", slug)
	if err != nil {
		return ""
	}
	return doc.URL
}

// providerSource resolves a provider given by local name, namespace/name or
// address to its source, using the module's required_providers first.
func providerSource(m *terraform.Module, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if strings.Contains(name, "/") {
		return name
	}
	if req, ok := m.RequiredProviders[name]; ok && req.Source != "" {
		return req.Source
	}
	return "hashicorp/" + name
}

// moduleConstraint is the version constraint the module sets for a
// provider address, or "" for none.
func moduleConstraint(m *terraform.Module, addr string) string {
	for local, req := range m.RequiredProviders {
		src := req.Source
		if src == "" {
			src = local
		}
		if strings.EqualFold(terraform.FullAddress(src), addr) {
			return req.Version
		}
	}
	return ""
}
