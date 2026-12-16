package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// SearchTool finds the resources, data sources and ephemeral resources that
// fit a question, across a provider's documentation.
type SearchTool struct{ E *Engine }

func (SearchTool) Name() string { return "tf_search" }
func (SearchTool) Description() string {
	return "Find which resources, data sources and ephemeral resources fit a need, across a provider's whole documentation for " +
		"the version the project uses: \"cloudfront logging v2\", \"rotate a secret\", \"private dns for a vpc\". It ranks pages by " +
		"their names and subcategories, then reads the best candidates and names the documentation section that matches with the " +
		"types its example combines (CloudFront v2 logging is the distribution plus aws_cloudwatch_log_delivery_source, " +
		"_destination and aws_cloudwatch_log_delivery), and argument lines that match. Use it before guessing a resource type; " +
		"then read the page with tf_docs and the exact arguments with tf_schema."
}
func (SearchTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"query":{"type":"string","description":"What you need, in words: cloudfront logging v2, s3 replication, key vault private endpoint"},
"provider":{"type":"string","description":"Provider source, e.g. hashicorp/aws; default the project's cloud providers"},
"version":{"type":"string","description":"Provider version; default the locked one, else the newest"},
"dir":{"type":"string","description":"Module whose providers and lock file to use; default the project root"},
"limit":{"type":"integer","description":"Most hits to show, default 8"}},
"required":["query"],"additionalProperties":false}`)
}
func (SearchTool) Kind() tools.Kind   { return tools.KindNetwork }
func (SearchTool) ParallelSafe() bool { return true }
func (t SearchTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in searchInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Action{}, err
	}
	return tools.Action{Tool: "tf_search", Kind: tools.KindNetwork, Risk: tools.RiskSafe, Target: "registry.terraform.io",
		Summary: "Search the provider documentation for " + in.Query}, nil
}

type searchInput struct {
	Query    string `json:"query"`
	Provider string `json:"provider"`
	Version  string `json:"version"`
	Dir      string `json:"dir"`
	Limit    int    `json:"limit"`
}

// searchedProviders are the providers a search covers when none is named:
// the project's cloud providers, not its helpers.
func (t SearchTool) providers(env *tools.Env, in searchInput) []string {
	if in.Provider != "" {
		return []string{in.Provider}
	}
	seen := map[string]bool{}
	var out []string
	add := func(m *terraform.Module) {
		for name, req := range m.RequiredProviders {
			src := req.Source
			if src == "" {
				src = "hashicorp/" + name
			}
			switch strings.TrimPrefix(strings.ToLower(src), "registry.terraform.io/") {
			case "hashicorp/random", "hashicorp/null", "hashicorp/archive", "hashicorp/local", "hashicorp/time", "hashicorp/tls",
				"hashicorp/http", "hashicorp/external", "hashicorp/cloudinit", "terraform.io/builtin/terraform":
				continue
			}
			key := strings.ToLower(terraform.FullAddress(src))
			if !seen[key] {
				seen[key] = true
				out = append(out, src)
			}
		}
	}
	if in.Dir != "" {
		if _, m, err := t.E.ModuleDir(env, in.Dir); err == nil {
			add(m)
		}
	} else {
		for _, m := range t.E.Workspace().Modules {
			add(m)
		}
	}
	sort.Strings(out)
	if len(out) > 3 {
		out = out[:3]
	}
	if len(out) == 0 {
		switch strings.ToLower(t.E.Cfg.Cloud.Main) {
		case "azure":
			out = []string{"hashicorp/azurerm"}
		case "gcp", "google":
			out = []string{"hashicorp/google"}
		default:
			out = []string{"hashicorp/aws"}
		}
	}
	return out
}

// lockedVersion is the version of a provider the project locks, else its
// constraint (the registry picks the newest match), else empty (newest).
func (t SearchTool) lockedVersion(source string) string {
	full := strings.ToLower(terraform.FullAddress(source))
	for _, m := range t.E.Workspace().Modules {
		for addr, v := range m.Locked {
			if strings.ToLower(addr) == full {
				return v
			}
		}
	}
	for _, m := range t.E.Workspace().Modules {
		for _, req := range m.RequiredProviders {
			if strings.ToLower(terraform.FullAddress(req.Source)) == full && req.Version != "" {
				return req.Version
			}
		}
	}
	return ""
}

func (t SearchTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in searchInput
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if strings.TrimSpace(in.Query) == "" {
		return tools.Errorf("say what you are looking for")
	}
	limit := in.Limit
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	type found struct {
		hit      terraform.SearchHit
		provider string
	}
	var all []found
	var headers, failed []string
	for _, src := range t.providers(env, in) {
		version := in.Version
		if version == "" {
			version = t.lockedVersion(src)
		}
		hits, err := t.E.Registry.SearchDocs(ctx, src, version, in.Query, limit)
		if err != nil {
			failed = append(failed, src+": "+err.Error())
			continue
		}
		label := src
		if version != "" {
			label += " " + version
		}
		headers = append(headers, label)
		for _, h := range hits {
			all = append(all, found{h, src})
		}
	}
	if len(all) == 0 {
		msg := fmt.Sprintf("Nothing in the documentation of %s matches %q.", strings.Join(headers, ", "), in.Query)
		if len(failed) > 0 {
			msg += " Not searched: " + strings.Join(failed, "; ") + "."
		}
		return &tools.Result{Content: msg, Summary: "no match"}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].hit.Score > all[j].hit.Score })
	if len(all) > limit {
		all = all[:limit]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Documentation of %s for %q:\n", strings.Join(headers, ", "), in.Query)
	for i, f := range all {
		h := f.hit
		kind := map[string]string{"resources": "resource", "data-sources": "data source", "ephemeral-resources": "ephemeral resource"}[h.Category]
		fmt.Fprintf(&b, "%d. %s (%s", i+1, h.Type, kind)
		if h.Subcategory != "" {
			fmt.Fprintf(&b, ", %s", h.Subcategory)
		}
		b.WriteString(")\n")
		switch {
		case h.Section != "" && len(h.SectionTypes) > 0:
			fmt.Fprintf(&b, "   Example %q combines: %s\n", h.Section, strings.Join(h.SectionTypes, ", "))
		case h.Section != "":
			fmt.Fprintf(&b, "   Example %q\n", h.Section)
		}
		for _, a := range h.Arguments {
			fmt.Fprintf(&b, "   %s\n", a)
		}
	}
	b.WriteString("Read a page with tf_docs (type, and section for a long page) and its exact arguments with tf_schema.")
	if len(failed) > 0 {
		b.WriteString("\nNot searched: " + strings.Join(failed, "; ") + ".")
	}
	shown, _ := textsafe.Reveal(textsafe.StripHidden(b.String()))
	return &tools.Result{Content: env.Limit(shown), Summary: fmt.Sprintf("%d match(es), first %s", len(all), all[0].hit.Type)}
}
