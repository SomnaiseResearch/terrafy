package providers

import (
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
	_, err := DefaultModel(config.Defaults())
	if err == nil || !strings.Contains(err.Error(), "set `model` in "+filepath.Join(home, "config.toml")+",") {
		t.Fatalf("got %v", err)
	}
}
