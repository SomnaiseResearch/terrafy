package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

func woSchema() map[string]Loaded {
	str := func(wo bool) *tfjson.SchemaAttribute {
		return &tfjson.SchemaAttribute{AttributeType: cty.String, Optional: true, WriteOnly: wo}
	}
	return map[string]Loaded{"registry.terraform.io/hashicorp/aws": {Schema: &tfjson.ProviderSchema{ResourceSchemas: map[string]*tfjson.Schema{
		"aws_db_instance": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
			"password": str(false), "password_wo": str(true), "password_wo_version": {AttributeType: cty.Number, Optional: true}, "username": str(false)}}},
		"aws_secretsmanager_secret_version": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
			"secret_string": str(false), "secret_string_wo": str(true), "secret_string_wo_version": {AttributeType: cty.Number, Optional: true}}}},
	}}}}
}

func TestMoveToWriteOnly(t *testing.T) {
	dir := t.TempDir()
	src := `variable "db_password" {
  type      = string
  sensitive = true
}

variable "api_token" {
  type      = string
  sensitive = true
}

resource "aws_db_instance" "main" {
  username = "app"
  password = var.db_password
}

resource "aws_secretsmanager_secret_version" "token" {
  secret_id     = "token"
  secret_string = var.api_token
}

output "token_used" {
  value     = var.api_token
  sensitive = true
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := ScanModule(dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := MoveToWriteOnly(m, woSchema())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.Moved, "|") != "aws_db_instance.main: password -> password_wo|aws_secretsmanager_secret_version.token: secret_string -> secret_string_wo" {
		t.Errorf("moved: %v", c.Moved)
	}
	if strings.Join(c.Ephemeral, ",") != "var.db_password" {
		t.Errorf("ephemeral: %v (var.api_token is read by an output)", c.Ephemeral)
	}
	out := string(c.Files[filepath.Join(dir, "main.tf")])
	for _, want := range []string{
		"password_wo         = var.db_password", "password_wo_version = 1",
		"secret_string_wo         = var.api_token", "secret_string_wo_version = 1",
		"  ephemeral = true\n}\n\nvariable \"api_token\"",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "  password = ") || strings.Contains(out, "secret_string = var") {
		t.Errorf("the stored argument is still there:\n%s", out)
	}
	if !strings.Contains(strings.Join(c.Notes, "\n"), "var.api_token is also used outside write-only arguments") {
		t.Errorf("notes: %v", c.Notes)
	}
}
