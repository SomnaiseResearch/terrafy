package terraform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	goversion "github.com/hashicorp/go-version"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Registry reads provider documentation and modules from the public
// Terraform Registry. The provider-docs endpoints are the ones HashiCorp's
// own MCP server uses; they are not formally documented, so every call
// degrades to a clear error instead of guessing.
type Registry struct {
	BaseURL   string
	UserAgent string
	CacheDir  string
	HTTP      *http.Client
}

// NewRegistry creates a client for registry.terraform.io.
func NewRegistry(cacheDir, ua string) *Registry {
	return &Registry{BaseURL: "https://registry.terraform.io", UserAgent: ua, CacheDir: cacheDir, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// errRegistryNotFound is a 404 answer of the registry.
var errRegistryNotFound = errors.New("not found in the registry")

// ProviderNotFoundError says that the registry has no provider of a name,
// for example the one a mistyped resource type points to.
type ProviderNotFoundError struct{ Namespace, Name string }

func (e *ProviderNotFoundError) Error() string {
	return fmt.Sprintf("the registry has no provider %s/%s", e.Namespace, e.Name)
}

func (r *Registry) get(ctx context.Context, path string, ttl time.Duration, out any) error {
	key := sha256.Sum256([]byte(path))
	cache := filepath.Join(r.CacheDir, "registry", hex.EncodeToString(key[:12])+".json")
	if st, err := os.Stat(cache); err == nil && (ttl == 0 || time.Since(st.ModTime()) < ttl) {
		if data, err := os.ReadFile(cache); err == nil && json.Unmarshal(data, out) == nil {
			return nil
		}
	}
	var data []byte
	for attempt := 0; ; attempt++ {
		d, status, err := r.fetch(ctx, path)
		// Transient failures (network, 5xx, 429, an empty or cut body) are
		// retried once after a short pause.
		transient := err != nil || status >= 500 || status == http.StatusTooManyRequests || (status == http.StatusOK && !json.Valid(d))
		if transient && attempt == 0 && ctx.Err() == nil {
			select {
			case <-ctx.Done():
			case <-time.After(1500 * time.Millisecond):
			}
			continue
		}
		if err != nil || status >= 500 || status == http.StatusTooManyRequests {
			// Offline or the registry is down: an expired copy beats none.
			if data, rerr := os.ReadFile(cache); rerr == nil && json.Unmarshal(data, out) == nil {
				return nil
			}
			if err != nil {
				return err
			}
		}
		if status == http.StatusNotFound {
			return fmt.Errorf("%w: %s", errRegistryNotFound, path)
		}
		if status >= 300 {
			return fmt.Errorf("registry HTTP %d for %s", status, path)
		}
		data = d
		break
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("registry answer for %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err == nil {
		_ = os.WriteFile(cache, data, 0o644)
	}
	return nil
}

func (r *Registry) fetch(ctx context.Context, path string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.BaseURL+path, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", r.UserAgent)
	req.Header.Set("Accept", "application/json")
	res, err := r.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, res.StatusCode, err
	}
	return data, res.StatusCode, nil
}

// ProviderVersion identifies a published provider version.
type ProviderVersion struct {
	ID      string
	Version string
}

// ProviderVersions lists published versions, newest first.
func (r *Registry) ProviderVersions(ctx context.Context, namespace, name string) ([]ProviderVersion, error) {
	var resp struct {
		Included []struct {
			ID         string `json:"id"`
			Type       string `json:"type"`
			Attributes struct {
				Version string `json:"version"`
			} `json:"attributes"`
		} `json:"included"`
	}
	path := fmt.Sprintf("/v2/providers/%s/%s?include=provider-versions", url.PathEscape(namespace), url.PathEscape(name))
	if err := r.get(ctx, path, 6*time.Hour, &resp); err != nil {
		if errors.Is(err, errRegistryNotFound) {
			return nil, &ProviderNotFoundError{Namespace: namespace, Name: name}
		}
		return nil, err
	}
	var out []ProviderVersion
	for _, inc := range resp.Included {
		if inc.Type == "provider-versions" {
			out = append(out, ProviderVersion{ID: inc.ID, Version: inc.Attributes.Version})
		}
	}
	sort.Slice(out, func(i, j int) bool { return compareVersions(out[i].Version, out[j].Version) > 0 })
	if len(out) == 0 {
		return nil, fmt.Errorf("no versions found for %s/%s", namespace, name)
	}
	return out, nil
}

// Doc is one documentation page.
type Doc struct {
	Provider string
	Version  string
	Category string
	Slug     string
	Title    string
	Content  string
	URL      string
}

// SplitSource splits "hashicorp/aws" or a full address into namespace and name.
func SplitSource(source string) (string, string) {
	parts := strings.Split(strings.TrimPrefix(FullAddress(source), "registry.terraform.io/"), "/")
	if len(parts) < 2 {
		return "hashicorp", parts[0]
	}
	return parts[len(parts)-2], parts[len(parts)-1]
}

// Doc fetches the documentation page of a resource, data source, function
// or guide for an exact provider version (latest when version is empty).
// DocNotFoundError says that a provider version has no page for a slug.
type DocNotFoundError struct {
	Category, Slug, Provider, Version string
}

func (e *DocNotFoundError) Error() string {
	return fmt.Sprintf("no %s documentation for %q in %s %s", e.Category, e.Slug, e.Provider, e.Version)
}

// resolveVersion picks a published version: the newest, an exact one, or
// the newest that matches a constraint such as "~> 6.0".
func (r *Registry) resolveVersion(ctx context.Context, ns, name, version string) (ProviderVersion, error) {
	versions, err := r.ProviderVersions(ctx, ns, name)
	if err != nil {
		return ProviderVersion{}, err
	}
	pv := versions[0]
	if version == "" {
		// The newest stable version: a prerelease of the next major version
		// may lack documentation or describe arguments that are not out yet.
		for _, v := range versions {
			if !strings.Contains(v.Version, "-") {
				return v, nil
			}
		}
		return pv, nil
	}
	for _, v := range versions {
		if v.Version == version {
			return v, nil
		}
	}
	if c, err := goversion.NewConstraint(version); err == nil {
		var best *goversion.Version
		found := false
		for _, v := range versions {
			if sv, err := goversion.NewVersion(v.Version); err == nil && sv.Prerelease() == "" && c.Check(sv) && (best == nil || sv.GreaterThan(best)) {
				best, pv, found = sv, v, true
			}
		}
		if found {
			return pv, nil
		}
	}
	return ProviderVersion{}, fmt.Errorf("version %s of %s/%s is not in the registry", version, ns, name)
}

// DocSlugs lists the page slugs of one category (for example guides) of a
// provider version.
func (r *Registry) DocSlugs(ctx context.Context, source, version, category string) ([]string, error) {
	ns, name := SplitSource(source)
	pv, err := r.resolveVersion(ctx, ns, name, version)
	if err != nil {
		return nil, err
	}
	var list struct {
		Data []struct {
			Attributes struct {
				Slug string `json:"slug"`
			} `json:"attributes"`
		} `json:"data"`
	}
	q := url.Values{}
	q.Set("filter[provider-version]", pv.ID)
	q.Set("filter[category]", category)
	q.Set("filter[language]", "hcl")
	q.Set("page[size]", "100")
	if err := r.get(ctx, "/v2/provider-docs?"+q.Encode(), 24*time.Hour, &list); err != nil {
		return nil, err
	}
	var out []string
	for _, d := range list.Data {
		out = append(out, d.Attributes.Slug)
	}
	sort.Strings(out)
	return out, nil
}

func (r *Registry) Doc(ctx context.Context, source, version, category, slug string) (*Doc, error) {
	ns, name := SplitSource(source)
	pv, err := r.resolveVersion(ctx, ns, name, version)
	if err != nil {
		return nil, err
	}
	var list struct {
		Data []struct {
			ID         string `json:"id"`
			Attributes struct {
				Title    string `json:"title"`
				Slug     string `json:"slug"`
				Category string `json:"category"`
			} `json:"attributes"`
		} `json:"data"`
	}
	q := url.Values{}
	q.Set("filter[provider-version]", pv.ID)
	q.Set("filter[category]", category)
	q.Set("filter[slug]", slug)
	q.Set("filter[language]", "hcl")
	if err := r.get(ctx, "/v2/provider-docs?"+q.Encode(), 24*time.Hour, &list); err != nil {
		return nil, err
	}
	// The Google provider documents *_iam_member, *_iam_binding and
	// *_iam_policy on one page per resource (storage_bucket_iam).
	if len(list.Data) == 0 {
		for _, suffix := range []string{"_iam_member", "_iam_binding", "_iam_policy"} {
			if strings.HasSuffix(slug, suffix) {
				q.Set("filter[slug]", strings.TrimSuffix(slug, suffix)+"_iam")
				if err := r.get(ctx, "/v2/provider-docs?"+q.Encode(), 24*time.Hour, &list); err != nil {
					return nil, err
				}
				break
			}
		}
	}
	// Some pages keep the provider prefix in their slug
	// (google_project_service next to storage_bucket).
	if len(list.Data) == 0 && (category == "resources" || category == "data-sources" || category == "ephemeral-resources") && !strings.HasPrefix(slug, name+"_") {
		q.Set("filter[slug]", name+"_"+slug)
		if err := r.get(ctx, "/v2/provider-docs?"+q.Encode(), 24*time.Hour, &list); err != nil {
			return nil, err
		}
	}
	if len(list.Data) == 0 {
		return nil, &DocNotFoundError{Category: category, Slug: slug, Provider: ns + "/" + name, Version: pv.Version}
	}
	var page struct {
		Data struct {
			Attributes struct {
				Title   string `json:"title"`
				Content string `json:"content"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := r.get(ctx, "/v2/provider-docs/"+url.PathEscape(list.Data[0].ID), 0, &page); err != nil {
		return nil, err
	}
	if found := list.Data[0].Attributes.Slug; found != "" {
		slug = found // the page's own slug, which may carry the provider prefix
	}
	return &Doc{
		Provider: ns + "/" + name,
		Version:  pv.Version,
		Category: category,
		Slug:     slug,
		Title:    page.Data.Attributes.Title,
		Content:  page.Data.Attributes.Content,
		URL:      fmt.Sprintf("https://registry.terraform.io/providers/%s/%s/%s/docs/%s/%s", ns, name, pv.Version, category, slug),
	}, nil
}

var headingRE = regexp.MustCompile(`(?m)^##\s+(.+)$`)

// Sections splits markdown into "## Heading" sections.
func Sections(md string) map[string]string {
	out := map[string]string{}
	locs := headingRE.FindAllStringSubmatchIndex(md, -1)
	for i, loc := range locs {
		title := strings.ToLower(strings.TrimSpace(md[loc[2]:loc[3]]))
		end := len(md)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		out[title] = strings.TrimSpace(md[loc[0]:end])
	}
	return out
}

// StripFrontMatter removes a leading YAML front matter block.
func StripFrontMatter(md string) string {
	if strings.HasPrefix(md, "---") {
		if i := strings.Index(md[3:], "\n---"); i >= 0 {
			return strings.TrimSpace(md[3+i+4:])
		}
	}
	return md
}

// ModuleHit is a module search result.
type ModuleHit struct {
	ID          string `json:"id"`
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	Provider    string `json:"provider"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Downloads   int    `json:"downloads"`
	Verified    bool   `json:"verified"`
	Source      string `json:"source"`
}

// SearchModules searches public modules.
func (r *Registry) SearchModules(ctx context.Context, query, provider string, limit int) ([]ModuleHit, error) {
	if limit <= 0 {
		limit = 10
	}
	q := url.Values{}
	q.Set("q", query)
	q.Set("limit", fmt.Sprint(limit))
	if provider != "" {
		q.Set("provider", provider)
	}
	var resp struct {
		Modules []ModuleHit `json:"modules"`
	}
	if err := r.get(ctx, "/v1/modules/search?"+q.Encode(), 6*time.Hour, &resp); err != nil {
		return nil, err
	}
	sort.SliceStable(resp.Modules, func(i, j int) bool {
		if resp.Modules[i].Verified != resp.Modules[j].Verified {
			return resp.Modules[i].Verified
		}
		return resp.Modules[i].Downloads > resp.Modules[j].Downloads
	})
	return resp.Modules, nil
}

// ModuleInterface describes a module's inputs and outputs.
type ModuleInterface struct {
	ID       string
	Version  string
	Source   string
	Inputs   []ModuleInput
	Outputs  []ModuleOutputDoc
	Provider []string
}

// ModuleInput is one module variable.
type ModuleInput struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Default     string `json:"default"`
	Required    bool   `json:"required"`
}

// ModuleOutputDoc is one module output.
type ModuleOutputDoc struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ModuleVersions lists the published versions of a registry module.
func (r *Registry) ModuleVersions(ctx context.Context, namespace, name, provider string) ([]string, error) {
	path := fmt.Sprintf("/v1/modules/%s/%s/%s/versions", url.PathEscape(namespace), url.PathEscape(name), url.PathEscape(provider))
	var resp struct {
		Modules []struct {
			Versions []struct {
				Version string `json:"version"`
			} `json:"versions"`
		} `json:"modules"`
	}
	if err := r.get(ctx, path, time.Hour, &resp); err != nil {
		return nil, err
	}
	var out []string
	for _, m := range resp.Modules {
		for _, v := range m.Versions {
			out = append(out, v.Version)
		}
	}
	return out, nil
}

// Module fetches a module's interface (latest version when version is empty).
func (r *Registry) Module(ctx context.Context, namespace, name, provider, version string) (*ModuleInterface, error) {
	path := fmt.Sprintf("/v1/modules/%s/%s/%s", url.PathEscape(namespace), url.PathEscape(name), url.PathEscape(provider))
	if version != "" {
		path += "/" + url.PathEscape(version)
	}
	var resp struct {
		ID      string `json:"id"`
		Version string `json:"version"`
		Source  string `json:"source"`
		Root    struct {
			Inputs               []ModuleInput     `json:"inputs"`
			Outputs              []ModuleOutputDoc `json:"outputs"`
			ProviderDependencies []struct {
				Name    string `json:"name"`
				Source  string `json:"source"`
				Version string `json:"version"`
			} `json:"provider_dependencies"`
		} `json:"root"`
	}
	if err := r.get(ctx, path, 24*time.Hour, &resp); err != nil {
		return nil, err
	}
	mi := &ModuleInterface{ID: resp.ID, Version: resp.Version, Source: resp.Source, Inputs: resp.Root.Inputs, Outputs: resp.Root.Outputs}
	for _, p := range resp.Root.ProviderDependencies {
		mi.Provider = append(mi.Provider, strings.TrimSpace(p.Source+" "+p.Version))
	}
	return mi, nil
}

var (
	docArgRE   = regexp.MustCompile("^\\s*\\*\\s+`([A-Za-z0-9_]+)`")
	docBlockRE = regexp.MustCompile("^(?:<a [^>]*></a>)?\\s*(?:An?|The|Each)\\s+`([A-Za-z0-9_]+)`\\s+block")
)

// DocMatches returns the passages of a documentation page that mention
// text (case-insensitive), each with before lines above and after lines
// below it; overlapping passages are merged.
func DocMatches(content, text string, before, after int) string {
	lines := strings.Split(content, "\n")
	needle := strings.ToLower(text)
	type span struct{ from, to int }
	var spans []span
	for i, l := range lines {
		if !strings.Contains(strings.ToLower(l), needle) {
			continue
		}
		from, to := max(0, i-before), min(len(lines), i+after+1)
		if n := len(spans); n > 0 && from <= spans[n-1].to {
			spans[n-1].to = max(spans[n-1].to, to)
			continue
		}
		spans = append(spans, span{from, to})
	}
	var parts []string
	for _, sp := range spans {
		parts = append(parts, strings.Join(lines[sp.from:sp.to], "\n"))
	}
	return strings.Join(parts, "\n\n[...]\n\n")
}

// DocOutline summarizes a long documentation page: its headings, the
// example (up to exampleMax bytes), and the names of its arguments and
// blocks, so the reader can ask for the parts it needs.
func DocOutline(content string, exampleMax int) string {
	var headings, args, blocks []string
	seen := map[string]bool{}
	section := ""
	for _, l := range strings.Split(content, "\n") {
		if strings.HasPrefix(l, "#") {
			headings = append(headings, strings.TrimSpace(l))
			section = strings.ToLower(strings.TrimSpace(strings.TrimLeft(l, "#")))
			continue
		}
		if m := docBlockRE.FindStringSubmatch(l); m != nil && !seen["block "+m[1]] {
			seen["block "+m[1]] = true
			blocks = append(blocks, m[1])
		}
		if strings.Contains(section, "argument") {
			if m := docArgRE.FindStringSubmatch(l); m != nil && !seen[m[1]] {
				seen[m[1]] = true
				args = append(args, m[1])
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "This page is long (%d KB), so here is its outline. Ask again with match set to an argument or block name to read about it, or with section=example, arguments, attributes or import.\n\n", len(content)/1024)
	b.WriteString("Sections: " + strings.Join(headings, " | ") + "\n\n")
	if len(args) > 0 {
		b.WriteString("Arguments: " + strings.Join(args, ", ") + "\n\n")
	}
	if len(blocks) > 0 {
		b.WriteString("Blocks: " + strings.Join(blocks, ", ") + "\n\n")
	}
	if ex, ok := Sections(content)["example usage"]; ok {
		if len(ex) > exampleMax {
			ex = ex[:exampleMax] + "\n[... example continues]"
		}
		b.WriteString("Example usage:\n" + ex + "\n")
	}
	return b.String()
}

// ProviderRepo is the source repository of a provider (its GitHub URL),
// as the registry lists it.
func (r *Registry) ProviderRepo(ctx context.Context, source string) (string, error) {
	ns, name := SplitSource(source)
	var resp struct {
		Source string `json:"source"`
	}
	if err := r.get(ctx, fmt.Sprintf("/v1/providers/%s/%s", url.PathEscape(ns), url.PathEscape(name)), 24*time.Hour, &resp); err != nil {
		return "", err
	}
	return strings.TrimSuffix(resp.Source, ".git"), nil
}
