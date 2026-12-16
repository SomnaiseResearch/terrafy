package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func envsProject(t *testing.T, files map[string]string) (*Engine, *tools.Env) {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return NewEngine(root, t.TempDir(), config.Defaults(), nil), &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
}

func sgState(name, port string) string {
	return `{"version": 4, "resources": [{"mode": "managed", "type": "aws_security_group_rule", "name": "` + name + `",
"instances": [{"attributes": {"id": "r", "from_port": ` + port + `, "type": "ingress"}, "sensitive_attributes": []}]}]}`
}

func TestEnvsComparesTwoRootModules(t *testing.T) {
	e, env := envsProject(t, map[string]string{
		"envs/stage/main.tf":          "variable \"size\" {}\nvariable \"db_password\" {\n  sensitive = true\n}\n",
		"envs/stage/terraform.tfvars": "size = \"small\"\ndb_password = \"pw-stage-1\"\n",
		"envs/prod/main.tf":           "terraform {\n  backend \"s3\" {}\n}\nvariable \"size\" {}\nvariable \"db_password\" {\n  sensitive = true\n}\n",
		"envs/prod/terraform.tfvars":  "size = \"large\"\ndb_password = \"pw-prod-2\"\n",
	})
	res := EnvsTool{E: e}.Run(context.Background(), env, json.RawMessage(`{}`))
	if res.IsError || !strings.Contains(res.Content, "envs/stage (backend local)") || !strings.Contains(res.Content, "envs/prod (backend s3)") {
		t.Fatalf("list: %+v", res)
	}
	res = EnvsTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"a":"envs/stage","b":"envs/prod"}`))
	if res.IsError {
		t.Fatal(res.Content)
	}
	for _, want := range []string{
		"envs/stage, as stage, against envs/prod, as prod",
		"- backend: local in stage, s3 in prod",
		`- size: "small" in stage, "large" in prod`,
		"- db_password: sensitive; the values differ",
		"Deployed: not compared (stage: no state; prod: remote backend; pass remote=true to pull it).",
	} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
	if strings.Contains(res.Content, "pw-") {
		t.Errorf("a secret is shown:\n%s", res.Content)
	}
}

func TestEnvsComparesTwoWorkspaces(t *testing.T) {
	e, env := envsProject(t, map[string]string{
		"infra/main.tf":                                     "variable \"port\" {}\n",
		"infra/env/blue.tfvars":                             "port = 8080\n",
		"infra/env/green.tfvars":                            "port = 9090\n",
		"infra/terraform.tfstate.d/blue/terraform.tfstate":  sgState("web", "8080"),
		"infra/terraform.tfstate.d/green/terraform.tfstate": sgState("web", "9090"),
	})
	res := EnvsTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"a":"infra","workspace_a":"blue","workspace_b":"green"}`))
	if res.IsError {
		t.Fatal(res.Content)
	}
	for _, want := range []string{
		"infra (workspace blue), as blue, against infra (workspace green), as green",
		"env/blue.tfvars for blue, env/green.tfvars for green",
		"- port: 8080 in blue, 9090 in green",
		"Deployed (1 object(s) in blue, 1 in green):",
		"- aws_security_group_rule.web from_port: 8080 in blue, 9090 in green",
	} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
	if strings.Contains(res.Content, "Modules:") || strings.Contains(res.Content, "Resources in the code:") {
		t.Errorf("one directory compared its code with itself:\n%s", res.Content)
	}
	res = EnvsTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"a":"infra"}`))
	if !res.IsError {
		t.Errorf("the same workspace twice was compared: %s", res.Content)
	}
	res = EnvsTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"a":"infra","workspace_a":"../x"}`))
	if !res.IsError {
		t.Errorf("a path as workspace was accepted")
	}
}
