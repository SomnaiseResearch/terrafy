package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeRegistry serves one google provider version whose docs mix slugs
// with and without the provider prefix, like the real one.
func fakeRegistry(t *testing.T) *Registry {
	t.Helper()
	pages := map[string]string{ // category/slug -> id
		"resources/storage_bucket":         "1",
		"resources/google_project_service": "2",
		"data-sources/client_config":       "3",
		"guides/provider_reference":        "4",
		"guides/version_7_upgrade":         "5",
		"overview/index":                   "6",
	}
	flaky := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/v2/providers/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"included": []any{
				map[string]any{"id": "77", "type": "provider-versions", "attributes": map[string]string{"version": "8.12.0"}},
			}})
		case r.URL.Path == "/v2/provider-docs":
			if flaky {
				flaky = false // the first answer is cut off, as seen in the wild
				_, _ = w.Write([]byte(`{"data": [`))
				return
			}
			cat, slug := r.URL.Query().Get("filter[category]"), r.URL.Query().Get("filter[slug]")
			var data []any
			for k, id := range pages {
				c, s, _ := strings.Cut(k, "/")
				if c == cat && (slug == "" || s == slug) {
					data = append(data, map[string]any{"id": id, "attributes": map[string]string{"slug": s, "category": c}})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case strings.HasPrefix(r.URL.Path, "/v2/provider-docs/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"attributes": map[string]string{"title": "x", "content": "## Example Usage\nok " + strings.TrimPrefix(r.URL.Path, "/v2/provider-docs/")}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	r := NewRegistry(t.TempDir(), "test")
	r.BaseURL = srv.URL
	return r
}

func TestRegistryDocSlugs(t *testing.T) {
	r := fakeRegistry(t)
	ctx := context.Background()
	if d, err := r.Doc(ctx, "hashicorp/google", "", "resources", "storage_bucket"); err != nil || !strings.Contains(d.Content, "ok 1") {
		t.Fatalf("storage_bucket: %v %+v", err, d)
	}
	if d, err := r.Doc(ctx, "hashicorp/google", "", "resources", "project_service"); err != nil || !strings.Contains(d.Content, "ok 2") {
		t.Fatalf("project_service with prefixed slug: %v %+v", err, d)
	}
	_, err := r.Doc(ctx, "hashicorp/google", "", "resources", "client_config")
	var nf *DocNotFoundError
	if !errors.As(err, &nf) || nf.Category != "resources" {
		t.Fatalf("missing page: %v", err)
	}
	slugs, err := r.DocSlugs(ctx, "hashicorp/google", "", "guides")
	if err != nil || strings.Join(slugs, ",") != "provider_reference,version_7_upgrade" {
		t.Fatalf("guides: %v %v", slugs, err)
	}
}

func TestErrorBlocksKeepExplanation(t *testing.T) {
	out := `
╷
│ Error: Invalid for_each argument
│
│   on network.tf line 84, in resource "aws_route_table" "private":
│   84:   for_each = local.azs
│     ├────────────────
│     │ local.azs is a list of string
│
│ The given "for_each" argument value is unsuitable: the "for_each" argument
│ must be a map, or set of strings, and you have provided a value of type
│ list of string.
╵
`
	es := errorBlocks(out)
	if len(es) != 1 {
		t.Fatalf("errors %v", es)
	}
	for _, want := range []string{"network.tf line 84", "Invalid for_each argument", "local.azs is a list of string", "you have provided a value of type list of string"} {
		if !strings.Contains(es[0], want) {
			t.Errorf("missing %q in %q", want, es[0])
		}
	}
	if strings.Contains(es[0], "84:") {
		t.Errorf("source line kept: %q", es[0])
	}
}

// Without a version the newest stable release is used, and an expired
// cache entry still answers when the registry cannot be reached.
func TestRegistryStableAndOffline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"included": []any{
			map[string]any{"id": "2", "type": "provider-versions", "attributes": map[string]string{"version": "9.0.0-beta1"}},
			map[string]any{"id": "1", "type": "provider-versions", "attributes": map[string]string{"version": "8.12.0"}},
		}})
	}))
	r := NewRegistry(t.TempDir(), "test")
	r.BaseURL = srv.URL
	pv, err := r.resolveVersion(context.Background(), "hashicorp", "google", "")
	if err != nil || pv.Version != "8.12.0" {
		t.Fatalf("default version %v %v", pv, err)
	}
	srv.Close()
	// Expire the cached version list, then ask again with the registry gone.
	entries, _ := os.ReadDir(filepath.Join(r.CacheDir, "registry"))
	past := time.Now().Add(-48 * time.Hour)
	for _, e := range entries {
		_ = os.Chtimes(filepath.Join(r.CacheDir, "registry", e.Name()), past, past)
	}
	pv, err = r.resolveVersion(context.Background(), "hashicorp", "google", "")
	if err != nil || pv.Version != "8.12.0" {
		t.Fatalf("offline: %v %v", pv, err)
	}
}
