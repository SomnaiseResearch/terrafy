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

// TestNamesLive checks names against S3 and DNS: a bucket name that is
// surely taken, one that is surely free, one built from tfvars, one the
// state holds, and one only known at plan. TERRAFY_NAMES_IT=1 (network).
func TestNamesLive(t *testing.T) {
	if os.Getenv("TERRAFY_NAMES_IT") == "" {
		t.Skip("set TERRAFY_NAMES_IT=1 to ask S3 and DNS")
	}
	root := t.TempDir()
	write := func(rel, s string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.tf", `variable "env" {
  type = string
}

resource "aws_s3_bucket" "taken" {
  bucket = "test"
}

resource "aws_s3_bucket" "free" {
  bucket = "terrafy-${var.env}-surely-unused-91827364"
}

resource "aws_s3_bucket" "mine" {
  bucket = "my-deployed-bucket-91827364"
}

resource "random_id" "x" {
  byte_length = 4
}

resource "aws_s3_bucket" "later" {
  bucket = "logs-${random_id.x.hex}"
}

resource "azurerm_storage_account" "sa" {
  name = "terrafysurelyunused9182"
}
`)
	write("terraform.tfvars", "env = \"prod\"\n")
	write("terraform.tfstate", `{"version": 4, "resources": [{"mode": "managed", "type": "aws_s3_bucket", "name": "mine",
"instances": [{"attributes": {"id": "my-deployed-bucket-91827364", "bucket": "my-deployed-bucket-91827364"}}]}]}`)
	e := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	res := NamesTool{E: e}.Run(context.Background(), env, json.RawMessage(`{}`))
	for _, want := range []string{
		`TAKEN: root module: aws_s3_bucket.taken "test"`,
		`FREE: root module: aws_s3_bucket.free "terrafy-prod-surely-unused-91827364"`,
		`OURS: root module: aws_s3_bucket.mine "my-deployed-bucket-91827364"`,
		`UNKNOWN: root module: aws_s3_bucket.later "(unknown)"`,
		`FREE: root module: azurerm_storage_account.sa "terrafysurelyunused9182"`,
	} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
	t.Log(res.Content)
}
