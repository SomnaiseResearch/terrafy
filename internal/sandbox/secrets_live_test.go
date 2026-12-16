package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestStateSecretsLive applies a generated password and a value marked
// sensitive in the sandbox and reads the state Terraform wrote: the
// inventory finds both in the format real states use. Runs only with
// TERRAFY_SANDBOX_IT=<engine>.
func TestStateSecretsLive(t *testing.T) {
	name := os.Getenv("TERRAFY_SANDBOX_IT")
	if name == "" {
		t.Skip("TERRAFY_SANDBOX_IT not set")
	}
	ctx := context.Background()
	eng, err := Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	bin, err := terraform.Detect(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	tf := `terraform {
  required_providers {
    aws    = { source = "hashicorp/aws", version = "~> 6.0" }
    random = { source = "hashicorp/random", version = "~> 3.7" }
  }
}
provider "aws" {
  region = "us-east-1"
}
resource "random_password" "db" {
  length = 20
}
resource "aws_ssm_parameter" "db" {
  name  = "/terrafy/secrets-live/db"
  type  = "SecureString"
  value = random_password.db.result
}
output "password" {
  value     = random_password.db.result
  sensitive = true
}
`
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(tf), 0o644); err != nil {
		t.Fatal(err)
	}
	inst, err := Start(ctx, eng, func(s string) { t.Log(s) })
	if err != nil {
		t.Fatal(err)
	}
	r := &terraform.Runner{Bin: bin, PluginCacheDir: os.Getenv("TF_PLUGIN_CACHE_DIR")}
	res := Apply(ctx, r, inst, ApplyOptions{Root: root, ModuleDir: root, WorkDir: t.TempDir(), Keep: true})
	if !res.Applied {
		t.Fatalf("apply: %s", res.Error)
	}
	secrets, err := terraform.StateSecrets(filepath.Join(res.CopyDir, "terraform.tfstate"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range secrets {
		got = append(got, s.Address+" "+s.Path)
	}
	text := strings.Join(got, "\n")
	t.Log("\n" + text)
	for _, want := range []string{"random_password.db result", "aws_ssm_parameter.db value", "output.password"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q", want)
		}
	}
}
