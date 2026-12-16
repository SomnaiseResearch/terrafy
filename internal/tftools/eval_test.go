package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestEvalTool evaluates locals with given variables, a for_each map,
// a value that needs a resource, and an expression that fails, offline.
func TestEvalTool(t *testing.T) {
	bin, err := terraform.Detect(context.Background(), "terraform")
	if err != nil {
		t.Skip("terraform not installed")
	}
	root := t.TempDir()
	src := `variable "azs" {
  type = list(string)
}

variable "cidr" {
  type    = string
  default = "10.0.0.0/16"
}

locals {
  subnets = { for i, az in var.azs : az => cidrsubnet(var.cidr, 8, i) }
}

resource "terraform_data" "x" {
  for_each = local.subnets
  input    = each.value
}
`
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), bin)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	in, _ := json.Marshal(map[string]any{
		"expressions": []string{"local.subnets", "keys(terraform_data.x)", "terraform_data.x[\"eu-central-1a\"].id", "cidrsubnet(var.cidr, 40, 1)", "{ oops"},
		"vars":        map[string]any{"azs": []string{"eu-central-1a", "eu-central-1b"}},
	})
	res := EvalTool{E: e}.Run(context.Background(), env, in)
	if res.IsError {
		t.Fatal(res.Content)
	}
	for _, want := range []string{
		`local.subnets =` + "\n" + `  {"eu-central-1a":"10.0.0.0/24","eu-central-1b":"10.0.1.0/24"}`,
		`keys(terraform_data.x) =` + "\n" + `  ["eu-central-1a","eu-central-1b"]`,
		"terraform_data.x[\"eu-central-1a\"].id\n  (known after apply",
		"cidrsubnet(var.cidr, 40, 1)\n  error: ",
		"{ oops\n  error: not an expression",
	} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
}
