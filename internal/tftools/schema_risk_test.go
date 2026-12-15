package tftools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestSchemaOfUndeclaredProviderAsks: reading a schema runs the
// provider's binary, so a provider the model names but the module does
// not declare is not read-only.
func TestSchemaOfUndeclaredProviderAsks(t *testing.T) {
	root := t.TempDir()
	src := `terraform {
  required_providers {
    datadog = { source = "DataDog/datadog" }
  }
}
`
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	tool := SchemaTool{E: &Engine{Root: root, Cfg: config.Defaults()}}
	env := &tools.Env{Root: root, WorkDir: root}
	for provider, want := range map[string]tools.Risk{
		"":                   tools.RiskSafe,
		"hashicorp/aws":      tools.RiskSafe,
		"datadog/datadog":    tools.RiskSafe,
		"attacker/innocuous": tools.RiskNormal,
	} {
		in, _ := json.Marshal(map[string]string{"type": "x_y", "provider": provider})
		a, err := tool.Describe(env, in)
		if err != nil {
			t.Fatal(err)
		}
		if a.Risk != want {
			t.Errorf("provider %q: risk %v, want %v", provider, a.Risk, want)
		}
	}
}
