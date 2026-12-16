package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEnvFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

const envMain = `terraform {
  required_version = "%s"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "%s"
    }
  }
}

variable "instance_type" {
  default = "t3.micro"
}

variable "db_password" {
  sensitive = true
}

variable "environment" {}

variable "log_bucket" {}

module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "%s"
}

module "app" {
  source = "../../modules/app"
}
`

func envState(engine, password, identifier string, extra string) string {
	return `{"version": 4, "resources": [
{"mode": "managed", "type": "aws_db_instance", "name": "this", "module": "module.db",
 "instances": [{"attributes": {"id": "` + identifier + `", "identifier": "` + identifier + `", "engine_version": "` + engine + `",
   "instance_class": "db.t4g.micro", "deletion_protection": false, "password": "` + password + `",
   "arn": "arn:aws:rds:eu-central-1:1:db:` + identifier + `", "tags": {"Name": "` + identifier + `"}},
  "sensitive_attributes": [[{"type": "get_attr", "value": "password"}]]}]}` + extra + `,
{"mode": "data", "type": "aws_caller_identity", "name": "me", "instances": [{"attributes": {"account_id": "1"}}]}
]}`
}

func TestCompareEnvs(t *testing.T) {
	root := t.TempDir()
	writeEnvFiles(t, root, map[string]string{
		"modules/app/main.tf": `resource "aws_s3_bucket" "b" {}`,
		"envs/stage/main.tf":  strings.Replace(envMain, "%s", ">= 1.9", 1) + "resource \"aws_cloudfront_distribution\" \"cdn\" {}\n",
		"envs/stage/terraform.tfvars": `instance_type = "t3.small"
db_password   = "stage-secret"
environment   = "stage"
log_bucket    = "app-staging-logs"
`,
		"envs/stage/terraform.tfstate": envState("16.4", "shared-secret", "app-stage-db",
			`, {"mode": "managed", "type": "aws_cloudfront_distribution", "name": "cdn", "instances": [{"attributes": {"id": "E1"}}]}`),
		"envs/prod/main.tf": strings.Replace(envMain, "%s", ">= 1.9", 1),
		"envs/prod/terraform.tfvars": `instance_type = "m5.large"
db_password   = "prod-secret"
environment   = "prod"
log_bucket    = "app-production-logs"
`,
		"envs/prod/terraform.tfstate": envState("15.7", "shared-secret", "app-prod-db", ""),
	})
	// The two sides differ in the provider constraint and the module version.
	stage := filepath.Join(root, "envs/stage/main.tf")
	prod := filepath.Join(root, "envs/prod/main.tf")
	for path, repl := range map[string][2]string{stage: {"~> 6.0", "6.9.0"}, prod: {"~> 5.0", "5.21.0"}} {
		data, _ := os.ReadFile(path)
		s := strings.Replace(string(data), "%s", repl[0], 1)
		s = strings.Replace(s, "%s", repl[1], 1)
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	side := func(dir, label string) EnvSide {
		m, err := ScanModule(filepath.Join(root, dir))
		if err != nil {
			t.Fatal(err)
		}
		state, _ := LocalState(m.Dir)
		return EnvSide{Label: label, Module: m, StatePath: state}
	}
	c, err := CompareEnvs(side("envs/stage", "stage"), side("envs/prod", "prod"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]EnvDifference{}
	for _, d := range c.Differences {
		got[d.Area+" "+d.Name] = d
	}
	want := map[string][2]string{
		"modules vpc":                                            {"terraform-aws-modules/vpc/aws 6.9.0", "terraform-aws-modules/vpc/aws 5.21.0"},
		"providers hashicorp/aws constraint":                     {"~> 6.0", "~> 5.0"},
		"inputs instance_type":                                   {`"t3.small"`, `"m5.large"`},
		"inputs db_password":                                     {"(sensitive)", "(sensitive)"},
		"code aws_cloudfront_distribution.cdn":                   {"declared", "(none)"},
		"deployed aws_cloudfront_distribution.cdn":               {"deployed", "(none)"},
		"deployed module.db.aws_db_instance.this engine_version": {`"16.4"`, `"15.7"`},
		"secrets module.db.aws_db_instance.this password":        {"same value", "same value"},
	}
	for key, w := range want {
		d, ok := got[key]
		if !ok {
			t.Errorf("missing %s; got %+v", key, c.Differences)
			continue
		}
		if d.A != w[0] || d.B != w[1] {
			t.Errorf("%s: %q / %q, want %q / %q", key, d.A, d.B, w[0], w[1])
		}
	}
	// Differences only by the environments' names, identifiers and the
	// shared local module are no differences.
	for key := range got {
		for _, noise := range []string{"environment", "log_bucket", "module app", "identifier", " arn", " id", "tags", "aws_caller_identity", "stage-secret", "prod-secret"} {
			if strings.Contains(key, noise) {
				t.Errorf("reported %s", key)
			}
		}
	}
	for _, d := range c.Differences {
		for _, secret := range []string{"shared-secret", "stage-secret", "prod-secret"} {
			if strings.Contains(d.A+d.B, secret) {
				t.Errorf("%s %s shows a secret: %+v", d.Area, d.Name, d)
			}
		}
	}
	if c.ObjectsA != 2 || c.ObjectsB != 1 {
		t.Errorf("objects %d and %d, want 2 and 1", c.ObjectsA, c.ObjectsB)
	}
}

func TestCompareEnvsFindsASharedSecretInVariableFiles(t *testing.T) {
	root := t.TempDir()
	writeEnvFiles(t, root, map[string]string{
		"a/main.tf":          "variable \"api_token\" {}\nvariable \"name\" {}\n",
		"a/terraform.tfvars": "api_token = \"tok-1\"\nname = \"x\"\n",
		"b/main.tf":          "variable \"api_token\" {}\nvariable \"name\" {}\n",
		"b/terraform.tfvars": "api_token = \"tok-1\"\nname = \"y\"\n",
	})
	ma, _ := ScanModule(filepath.Join(root, "a"))
	mb, _ := ScanModule(filepath.Join(root, "b"))
	c, err := CompareEnvs(EnvSide{Label: "a", Module: ma}, EnvSide{Label: "b", Module: mb})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Differences) != 2 || c.Differences[0].Area != "secrets" || c.Differences[0].Name != "var.api_token" || c.Differences[1].Name != "name" {
		t.Fatalf("differences: %+v", c.Differences)
	}
	if c.ObjectsA != -1 {
		t.Errorf("objects counted without a state: %d", c.ObjectsA)
	}
}

func TestEnvNormalizer(t *testing.T) {
	same := envNormalizer("stage", "prod")
	for _, pair := range [][2]string{
		{"app-stage-db", "app-prod-db"},
		{"app-staging-logs", "app-production-logs"},
		{"STAGE.example.com", "prod.example.com"},
		{"stage", "prod"},
	} {
		if same(pair[0]) != same(pair[1]) {
			t.Errorf("%q and %q differ after normalization: %q, %q", pair[0], pair[1], same(pair[0]), same(pair[1]))
		}
	}
	for _, pair := range [][2]string{{"stagecoach", "prodigy"}, {"t3.small", "m5.large"}, {"app-stage-db", "app-prod-cache"}} {
		if same(pair[0]) == same(pair[1]) {
			t.Errorf("%q and %q compare as the same", pair[0], pair[1])
		}
	}
}

func TestWorkspaceVarFiles(t *testing.T) {
	root := t.TempDir()
	writeEnvFiles(t, root, map[string]string{"prod.tfvars": "", "envs/prod.tfvars": "", "envs/stage.tfvars": "", "vars/prod.tfvars.json": "{}"})
	got := WorkspaceVarFiles(root, "prod")
	if len(got) != 3 || !strings.HasSuffix(got[0], "/prod.tfvars") || !strings.HasSuffix(got[2], "vars/prod.tfvars.json") {
		t.Fatalf("got %v", got)
	}
	if WorkspaceVarFiles(root, "default") != nil || WorkspaceVarFiles(root, "../x") != nil {
		t.Fatal("default or a path found files")
	}
}
