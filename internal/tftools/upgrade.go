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
	"github.com/SomnaiseResearch/terrafy/internal/tools"
	"github.com/SomnaiseResearch/terrafy/internal/upgrade"
)

// UpgradeTool reports what upgrading a provider breaks in a module, before
// anything changes.
type UpgradeTool struct{ E *Engine }

func (UpgradeTool) Name() string { return "tf_upgrade" }
func (UpgradeTool) Description() string {
	return "Check what upgrading a provider breaks in a module before changing anything. The module is checked against the schema of " +
		"the provider version it uses and of the target version; the problems only the target has are listed: resource types or arguments " +
		"the target removed, arguments it now requires, deprecations, and the provider's upgrade guide. Use it first when asked to upgrade " +
		"a provider; then raise the version constraint, run tf_init with upgrade, fix every listed change (read the guide with tf_docs), " +
		"and run tf_check. A new major version can change behavior the schema does not show, so also review the plan."
}
func (UpgradeTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"provider":{"type":"string","description":"Provider to upgrade: its local name (aws), namespace/name (hashicorp/aws) or full address"},
"to":{"type":"string","description":"Target version: latest (default), a major version (6), a minor version (6.2), an exact version (6.2.1) or a constraint (~> 6.0)"},
"dir":{"type":"string","description":"Module directory; default the project root"}},"required":["provider"],"additionalProperties":false}`)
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
	_, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	source := providerSource(m, in.Provider)
	if source == "" {
		return tools.Errorf("no provider named %q", in.Provider)
	}
	progress := func(s string) {
		if env.Emit != nil {
			env.Emit(tools.Progress{CallID: env.CallID, Text: s})
		}
	}
	current := t.E.SchemasFor(ctx, m)
	addr := terraform.FullAddress(source)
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
	target, err := t.E.Schemas.LoadProvider(ctx, source, constraint, progress)
	if err != nil {
		return tools.Errorf("could not load %s %s: %v", source, in.To, err)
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
	name := strings.TrimPrefix(target.Address, "registry.terraform.io/")
	from := r.From
	if from == "" {
		from = "?"
	}
	summary := fmt.Sprintf("%s %s → %s: %d to change, %d deprecated", name, from, r.To, r.Breaking(), len(r.Changes)-r.Breaking())
	return &tools.Result{Content: env.Limit(r.Text()), Summary: summary, Display: r}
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
