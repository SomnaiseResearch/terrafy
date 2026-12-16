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

const postureWeb = `variable "ssh_cidrs" {
  type = list(string)
}

%sresource "aws_security_group" "web" {
  name = "web"

  ingress {
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = var.ssh_cidrs
  }
}
`

const postureState = `{"version": 4, "resources": [
{"mode": "managed", "type": "aws_security_group", "name": "web", "module": "module.web",
 "instances": [{"attributes": {"id": "sg-1", "name": "web",
   "ingress": [{"from_port": 22, "to_port": 22, "protocol": "tcp", "cidr_blocks": ["0.0.0.0/0"]}]}, "sensitive_attributes": []}]}]}`

func postureProject(t *testing.T, ignore string) (*Engine, *tools.Env) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"modules/web/main.tf":         strings.Replace(postureWeb, "%s", ignore, 1),
		"envs/prod/main.tf":           "module \"web\" {\n  source    = \"../../modules/web\"\n  ssh_cidrs = [\"0.0.0.0/0\"]\n}\n",
		"envs/prod/terraform.tfstate": postureState,
	}
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Defaults()
	return NewEngine(root, t.TempDir(), cfg, nil), &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
}

// The code scan sees cidr_blocks = var.ssh_cidrs; the state holds what the
// variable gave it.
func TestScanDeployedFindsWhatVariablesSet(t *testing.T) {
	e, env := postureProject(t, "")
	code := ScanTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"dir":"modules/web","tools":["policy"]}`))
	if strings.Contains(code.Content, "TFY-AWS-001") {
		t.Fatalf("the code scan already sees the open port, the test proves nothing:\n%s", code.Content)
	}
	res := ScanTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"deployed":true}`))
	if res.IsError {
		t.Fatal(res.Content)
	}
	want := "[HIGH] TFY-AWS-001 Security group allows SSH or RDP from the internet: module.web.aws_security_group.web at modules/web/main.tf:5"
	if !strings.Contains(res.Content, want) || !strings.Contains(res.Content, "envs/prod: 1 finding(s) in 1 deployed object(s)") {
		t.Fatalf("missing %q in:\n%s", want, res.Content)
	}
	a, err := ScanTool{E: e}.Describe(env, json.RawMessage(`{"deployed":true}`))
	if err != nil || a.Risk != tools.RiskSafe || a.Kind != tools.KindRead {
		t.Errorf("a local check asks: %+v", a)
	}
	a, _ = ScanTool{E: e}.Describe(env, json.RawMessage(`{"deployed":true,"remote":true}`))
	if a.Risk != tools.RiskNormal {
		t.Errorf("a remote check does not ask: %+v", a)
	}
}

func TestScanDeployedKeepsIgnoresFromTheCode(t *testing.T) {
	e, env := postureProject(t, "# terrafy:ignore:TFY-AWS-001 bastion host, reviewed\n")
	res := ScanTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"deployed":true}`))
	if res.IsError || strings.Contains(res.Content, "TFY-AWS-001") || !strings.Contains(res.Content, "no finding at or above") {
		t.Fatalf("a finding accepted in the code is reported for what is deployed:\n%s", res.Content)
	}
}
