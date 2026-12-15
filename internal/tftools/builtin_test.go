package tftools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestDocsOfBuiltinTypes: the registry has no pages for the provider built
// into Terraform, so docs points to Terraform's pages instead of failing.
func TestDocsOfBuiltinTypes(t *testing.T) {
	dir := t.TempDir()
	tool := DocsTool{E: NewEngine(dir, t.TempDir(), config.Defaults(), nil)}
	env := &tools.Env{Root: dir, WorkDir: dir}
	docs := func(in map[string]string) *tools.Result {
		raw, _ := json.Marshal(in)
		return tool.Run(context.Background(), env, raw)
	}
	for _, c := range []struct {
		in   map[string]string
		page string
	}{
		{map[string]string{"type": "terraform_data"}, "https://developer.hashicorp.com/terraform/language/resources/terraform-data"},
		{map[string]string{"type": "terraform_remote_state", "kind": "data"}, "https://developer.hashicorp.com/terraform/language/state/remote-state-data"},
	} {
		res := docs(c.in)
		if res.IsError || !strings.Contains(res.Content, "is built into Terraform (provider terraform.io/builtin/terraform)") || !strings.Contains(res.Content, c.page) {
			t.Errorf("%v: %+v", c.in, res)
		}
	}
	if res := docs(map[string]string{"type": "terraform_bogus"}); !res.IsError || !strings.Contains(res.Content, "terraform_data: https://") {
		t.Errorf("an unknown built-in type: %+v", res)
	}
}

// TestSchemaOfBuiltinType: tf_schema (and terrafy schema) show the schema
// of terraform_data from the binary instead of a registry provider.
func TestSchemaOfBuiltinType(t *testing.T) {
	ctx := context.Background()
	bin, err := terraform.Detect(ctx, "")
	if err != nil {
		t.Skip("terraform not installed")
	}
	dir := t.TempDir()
	tool := SchemaTool{E: NewEngine(dir, t.TempDir(), config.Defaults(), bin)}
	raw, _ := json.Marshal(map[string]string{"type": "terraform_data"})
	res := tool.Run(ctx, &tools.Env{Root: dir, WorkDir: dir}, raw)
	if res.IsError || !strings.Contains(res.Content, "triggers_replace") || !strings.Contains(res.Content, "Schema of terraform.io/builtin/terraform "+bin.Name+"-"+bin.Version) {
		t.Fatalf("%+v", res)
	}
}

// TestDocsOfUnknownType: a type whose prefix names no provider is reported
// as a type that does not exist, not as a registry path.
func TestDocsOfUnknownType(t *testing.T) {
	registry := httptest.NewServer(http.NotFoundHandler())
	defer registry.Close()
	dir := t.TempDir()
	e := NewEngine(dir, t.TempDir(), config.Defaults(), nil)
	e.Registry.BaseURL = registry.URL
	res := DocsTool{E: e}.Run(context.Background(), &tools.Env{Root: dir, WorkDir: dir}, []byte(`{"type":"not_a_real_type"}`))
	want := "no resource type not_a_real_type exists: the registry has no provider hashicorp/not. Check the name"
	if !res.IsError || !strings.HasPrefix(res.Content, want) {
		t.Fatalf("got %+v", res)
	}
}
