package providers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// TestNoModelHintNamesTheConfigFile: without a model, the hint (shown by
// the interface, terrafy init and terrafy doctor) names the configuration
// file Terrafy reads, also when TERRAFY_HOME moves it.
func TestNoModelHintNamesTheConfigFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no `ant auth login` profile
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	for _, p := range llm.Presets {
		if p.APIKeyEnv != "" {
			t.Setenv(p.APIKeyEnv, "")
		}
	}
	home := t.TempDir()
	t.Setenv(brand.EnvVar("HOME"), home)
	cfg := config.Defaults()
	for _, id := range []string{"ollama", "lmstudio", "vllm"} {
		// No local server answers here.
		cfg.Providers[id] = config.Provider{BaseURL: "http://127.0.0.1:1/v1"}
	}
	err := NoModelError(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "`model` in "+filepath.Join(home, "config.toml")+",") {
		t.Fatalf("got %v", err)
	}
}

// TestAvailableModelsListsEveryProvider: with keys for two providers and
// no preference between them, both providers' chat models are offered,
// embedding models are not, and listed context windows reach LookupModel.
func TestAvailableModelsListsEveryProvider(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	for _, p := range llm.Presets {
		if p.APIKeyEnv != "" {
			t.Setenv(p.APIKeyEnv, "")
		}
	}
	t.Setenv(brand.EnvVar("HOME"), t.TempDir())
	serve := func(body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer k" {
				http.Error(w, "no", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(body))
		}))
	}
	a := serve(`{"data":[{"id":"coder-large","context_length":262144,"supported_parameters":["tools"],"pricing":{"prompt":"0.0000004","completion":"0.0000016"}},
{"id":"chat-only","supported_parameters":["temperature"]},{"id":"text-embedding-3"}]}`)
	defer a.Close()
	b := serve(`{"data":[{"id":"fast-1"}]}`)
	defer b.Close()
	cfg := config.Defaults()
	cfg.Providers["one"] = config.Provider{Type: "openai", BaseURL: a.URL + "/v1", APIKey: "k"}
	cfg.Providers["two"] = config.Provider{Type: "openai", BaseURL: b.URL + "/v1", APIKey: "k"}
	for _, id := range []string{"ollama", "lmstudio", "vllm"} {
		cfg.Providers[id] = config.Provider{BaseURL: "http://127.0.0.1:1/v1"}
	}
	var keys []string
	for _, l := range AvailableModels(context.Background(), cfg) {
		for _, m := range l.Models {
			keys = append(keys, m.Key())
		}
	}
	if strings.Join(keys, ",") != "one/coder-large,two/fast-1" {
		t.Fatalf("offered %v", keys)
	}
	m := llm.LookupModel("one", "coder-large")
	if m.ContextWindow != 262144 || !m.PriceKnown || m.InputPrice < 0.39 || m.InputPrice > 0.41 {
		t.Fatalf("listed metadata not used: %+v", m)
	}
}
