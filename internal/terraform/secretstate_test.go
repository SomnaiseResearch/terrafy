package terraform

import (
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

func attr(sensitive, writeOnly, computed, optional bool) *tfjson.SchemaAttribute {
	return &tfjson.SchemaAttribute{AttributeType: cty.String, Sensitive: sensitive, WriteOnly: writeOnly, Computed: computed, Optional: optional}
}

// TestSecretsInState: the check names the write-only twin of a sensitive
// argument, the ephemeral resource for a data source that reads secrets
// and for a generator, and stays quiet where the schema offers nothing.
func TestSecretsInState(t *testing.T) {
	aws := &tfjson.ProviderSchema{
		ResourceSchemas: map[string]*tfjson.Schema{
			"aws_db_instance": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
				"password": attr(true, false, false, true), "password_wo": attr(true, true, false, true),
				"password_wo_version": {AttributeType: cty.Number, Optional: true}, "username": attr(false, false, false, true),
			}}},
			"aws_ssm_parameter": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
				"name": attr(false, false, false, true), "value": attr(true, false, true, true), "value_wo": attr(true, true, false, true),
			}}},
			"aws_iam_user": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{"name": attr(false, false, false, true)}}},
		},
		DataSourceSchemas: map[string]*tfjson.Schema{
			"aws_secretsmanager_secret_version": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
				"secret_id": attr(false, false, false, true), "secret_string": attr(true, false, true, false),
			}}},
			"aws_vpc": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{"id": attr(false, false, true, true)}}},
		},
		EphemeralResourceSchemas: map[string]*tfjson.Schema{
			"aws_secretsmanager_secret_version": {Block: &tfjson.SchemaBlock{}},
			"aws_ssm_parameter":                 {Block: &tfjson.SchemaBlock{}},
		},
	}
	random := &tfjson.ProviderSchema{
		ResourceSchemas: map[string]*tfjson.Schema{"random_password": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
			"length": {AttributeType: cty.Number, Required: true}, "result": attr(true, false, true, false),
		}}}},
		EphemeralResourceSchemas: map[string]*tfjson.Schema{"random_password": {Block: &tfjson.SchemaBlock{}}},
	}
	loaded := map[string]Loaded{
		"registry.terraform.io/hashicorp/aws":    {Address: "registry.terraform.io/hashicorp/aws", Version: "6.75.0", Schema: aws},
		"registry.terraform.io/hashicorp/random": {Address: "registry.terraform.io/hashicorp/random", Version: "3.7.2", Schema: random},
	}
	m := &Module{RequiredProviders: map[string]ProviderReq{"aws": {Source: "hashicorp/aws"}, "random": {Source: "hashicorp/random"}}}
	src := `resource "random_password" "db" {
  length = 24
}

resource "aws_db_instance" "main" {
  username = "app"
  password = random_password.db.result
}

resource "aws_db_instance" "already" {
  username            = "app"
  password_wo         = "x"
  password_wo_version = 1
}

resource "aws_ssm_parameter" "token" {
  name  = "/app/token"
  value = "secret"
}

data "aws_secretsmanager_secret_version" "api" {
  secret_id = "api"
}

data "aws_vpc" "main" {}

resource "aws_iam_user" "ci" {
  name = "ci"
}
`
	issues := SecretsInState("main.tf", []byte(src), m, loaded)
	got := map[string]string{}
	for _, i := range issues {
		got[i.Address] += i.Message + " | "
	}
	want := map[string][]string{
		"random_password.db":                         {`has the ephemeral resource "random_password"`, "random 3.7.2", "Terraform 1.10"},
		"aws_db_instance.main":                       {`"password" is stored in the state`, `offers "password_wo"`, `change "password_wo_version"`, "Terraform 1.11"},
		"aws_ssm_parameter.token":                    {`offers "value_wo"`},
		"data.aws_secretsmanager_secret_version.api": {"stores secret_string in the state", `ephemeral resource "aws_secretsmanager_secret_version"`},
	}
	for addr, parts := range want {
		for _, p := range parts {
			if !strings.Contains(got[addr], p) {
				t.Errorf("%s: no %q in %q", addr, p, got[addr])
			}
		}
	}
	if len(issues) != len(want) {
		t.Errorf("%d issues, want %d: %v", len(issues), len(want), got)
	}
	if strings.Contains(got["aws_ssm_parameter.token"], "keeps the value it generates") {
		t.Error("a parameter the configuration sets was taken for a generator")
	}
}
