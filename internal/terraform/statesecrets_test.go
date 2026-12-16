package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

// TestStateSecrets lists the sensitive values a state holds with how to
// keep each out, skips empty ones, and never reads out a value.
func TestStateSecrets(t *testing.T) {
	state := `{
  "version": 4, "terraform_version": "1.13.1", "serial": 3, "lineage": "x",
  "outputs": {
    "db_password": {"value": "hunter2", "type": "string", "sensitive": true},
    "endpoint": {"value": "db.example.com", "type": "string"}
  },
  "resources": [
    {"mode": "managed", "type": "aws_db_instance", "name": "main", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"attributes": {"password": "s3cret", "username": "admin"},
       "sensitive_attributes": [[{"type": "get_attr", "value": "password"}]]}]},
    {"mode": "managed", "type": "aws_db_instance", "name": "replica", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
     "instances": [{"attributes": {"password": null},
       "sensitive_attributes": [[{"type": "get_attr", "value": "password"}]]}]},
    {"mode": "managed", "type": "random_password", "name": "db", "provider": "provider[\"registry.terraform.io/hashicorp/random\"]",
     "instances": [{"index_key": "app", "attributes": {"result": "x"},
       "sensitive_attributes": [[{"type": "get_attr", "value": "result"}]]}]},
    {"mode": "data", "type": "aws_secretsmanager_secret_version", "name": "api", "module": "module.app",
     "instances": [{"attributes": {"secret_string": "token", "versions": [{"secret": "a"}]},
       "sensitive_attributes": [[{"type": "get_attr", "value": "secret_string"}], [{"type": "get_attr", "value": "versions"}, {"type": "index", "value": {"value": 0, "type": "number"}}, {"type": "get_attr", "value": "secret"}]]}]}
  ]
}`
	path := filepath.Join(t.TempDir(), "terraform.tfstate")
	if err := os.WriteFile(path, []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	str := &tfjson.SchemaAttribute{AttributeType: cty.String}
	loaded := map[string]Loaded{
		"registry.terraform.io/hashicorp/aws": {Schema: &tfjson.ProviderSchema{
			ResourceSchemas: map[string]*tfjson.Schema{"aws_db_instance": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
				"password": {AttributeType: cty.String, Sensitive: true, Optional: true}, "password_wo": {AttributeType: cty.String, WriteOnly: true, Optional: true},
				"password_wo_version": {AttributeType: cty.Number, Optional: true}, "username": str,
			}}}},
			EphemeralResourceSchemas: map[string]*tfjson.Schema{"aws_secretsmanager_secret_version": {}},
		}},
		"registry.terraform.io/hashicorp/random": {Schema: &tfjson.ProviderSchema{
			ResourceSchemas:          map[string]*tfjson.Schema{"random_password": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{"result": {AttributeType: cty.String, Sensitive: true, Computed: true}, "length": {AttributeType: cty.Number, Required: true}}}}},
			EphemeralResourceSchemas: map[string]*tfjson.Schema{"random_password": {}},
		}},
	}
	secrets, err := StateSecrets(path, loaded)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range secrets {
		got = append(got, s.Address+" "+s.Path+" | "+s.Fix)
	}
	text := strings.Join(got, "\n")
	for _, want := range []string{
		`aws_db_instance.main password | use the write-only argument password_wo, which Terraform never stores (Terraform 1.11 or later; tf_write_only rewrites it), with password_wo_version to change it`,
		`module.app.data.aws_secretsmanager_secret_version.api secret_string | read it with ephemeral "aws_secretsmanager_secret_version"`,
		`module.app.data.aws_secretsmanager_secret_version.api versions[0].secret`,
		`output.db_password  | root module outputs are stored in the state`,
		`random_password.db["app"] result | generate it with ephemeral "random_password"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if len(secrets) != 5 || strings.Contains(text, "replica") || strings.Contains(text, "endpoint") {
		t.Errorf("an empty or not sensitive value was listed:\n%s", text)
	}
	for _, v := range []string{"hunter2", "s3cret", "token"} {
		if strings.Contains(text, v) {
			t.Errorf("a secret value leaked: %s", v)
		}
	}
}

// TestStringParameterIsNoLikelySecret: the provider marks every SSM
// parameter value sensitive; a String parameter is worded as most likely
// configuration, a SecureString keeps the write-only advice.
func TestStringParameterIsNoLikelySecret(t *testing.T) {
	dir := t.TempDir()
	state := `{"version": 4, "terraform_version": "1.13.1", "serial": 1, "lineage": "x", "outputs": {}, "resources": [
{"mode": "managed", "type": "aws_ssm_parameter", "name": "url", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
 "instances": [{"attributes": {"type": "String", "value": "https://api.example"}, "sensitive_attributes": [[{"type": "get_attr", "value": "value"}]]}]},
{"mode": "managed", "type": "aws_ssm_parameter", "name": "pw", "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
 "instances": [{"attributes": {"type": "SecureString", "value": "x"}, "sensitive_attributes": [[{"type": "get_attr", "value": "value"}]]}]}]}`
	p := filepath.Join(dir, "terraform.tfstate")
	if err := os.WriteFile(p, []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := StateSecrets(p, nil)
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %+v", err, got)
	}
	for _, s := range got {
		plain := strings.Contains(s.Fix, "most likely no secret")
		if (s.Address == "aws_ssm_parameter.url") != plain {
			t.Errorf("%s: %q", s.Address, s.Fix)
		}
	}
}
