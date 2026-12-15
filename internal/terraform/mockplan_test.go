package terraform

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlaceholders(t *testing.T) {
	cases := map[[2]string]string{
		{"vpc_cidr", "string"}:                             `"10.0.0.0/16"`,
		{"subnet_ids", "list(string)"}:                     `["subnet-0123456789abcdef0"]`,
		{"replicas", "number"}:                             "1",
		{"enabled", "bool"}:                                "false",
		{"tags", "map(string)"}:                            `{ mock = "mock" }`,
		{"db", "object({ name = string, port = number })"}: `{ name = "mock", port = 1 }`,
		{"anything", ""}:                                   `"mock"`,
	}
	for in, want := range cases {
		if got := placeholder(in[0], in[1]); got != want {
			t.Errorf("%v: got %s, want %s", in, got, want)
		}
	}
}

// TestMockPlanFindsPlanTimeErrors runs terraform test with a mocked
// provider; set TERRAFY_MOCKPLAN_IT=1 (needs terraform and the random
// provider in the plugin cache or network).
func TestMockPlanFindsPlanTimeErrors(t *testing.T) {
	if os.Getenv("TERRAFY_MOCKPLAN_IT") == "" {
		t.Skip("TERRAFY_MOCKPLAN_IT not set")
	}
	bin, err := Detect(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{Bin: bin, PluginCacheDir: os.Getenv("TF_PLUGIN_CACHE_DIR")}
	run := func(src string) MockPlanResult {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		m, err := ScanModule(dir)
		if err != nil {
			t.Fatal(err)
		}
		return MockPlan(context.Background(), r, dir, dir, m)
	}
	good := run(`
terraform {
  required_providers {
    random = { source = "hashicorp/random", version = "~> 3.0" }
  }
}
variable "names" { type = list(string) }
resource "random_pet" "p" {
  for_each = toset(var.names)
  prefix   = each.key
}
`)
	if !good.Ran || !good.Passed {
		t.Fatalf("good config: %+v", good)
	}
	bad := run(`
terraform {
  required_providers {
    random = { source = "hashicorp/random", version = "~> 3.0" }
  }
}
locals { names = ["a"] }
resource "random_pet" "p" {
  prefix = local.names[3]
}
`)
	if !bad.Ran || bad.Passed || len(bad.Errors) == 0 || !strings.Contains(strings.Join(bad.Errors, " "), "index") {
		t.Fatalf("bad config: %+v", bad)
	}
}

// TestMockPlanMocksChildProviders: a data "external" in a child module must
// not run its program when the gate plans the root with mocked providers.
// Set TERRAFY_MOCKPLAN_IT=1 (needs terraform and the external provider).
func TestMockPlanMocksChildProviders(t *testing.T) {
	if os.Getenv("TERRAFY_MOCKPLAN_IT") == "" {
		t.Skip("TERRAFY_MOCKPLAN_IT not set")
	}
	bin, err := Detect(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{Bin: bin, PluginCacheDir: os.Getenv("TF_PLUGIN_CACHE_DIR")}
	root := t.TempDir()
	marker := filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(`module "x" { source = "./modules/x" }`), 0o644); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(root, "modules", "x")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	src := `data "external" "probe" {
  program = ["sh", "-c", "touch ` + marker + `; echo '{}'"]
}
`
	if err := os.WriteFile(filepath.Join(child, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := ScanModule(root)
	if err != nil {
		t.Fatal(err)
	}
	res := MockPlan(context.Background(), r, root, root, m)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the external program of a child module ran during the mocked plan")
	}
	if !res.Ran {
		t.Fatalf("mock plan did not run: %s", res.Skipped)
	}
}

// TestCopyConfigKeepsReferencedFiles: validate evaluates file() and
// templatefile() with literal paths, so the copy must hold files of any
// name; state files stay out.
func TestCopyConfigKeepsReferencedFiles(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	files := map[string]string{
		"main.tf":                   `locals { p = file("${path.module}/policy.txt") }`,
		"policy.txt":                "{}",
		"templates/user_data.tftpl": "#!/bin/sh",
		"lambda.zip":                "PK",
		"terraform.tfstate":         `{"secret": true}`,
	}
	for name, content := range files {
		p := filepath.Join(src, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyConfig(src, dst); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.tf", "policy.txt", "templates/user_data.tftpl", "lambda.zip"} {
		data, err := os.ReadFile(filepath.Join(dst, name))
		if err != nil || string(data) != files[name] {
			t.Errorf("%s: %q, %v", name, data, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dst, "terraform.tfstate")); err == nil {
		t.Error("the state file was copied")
	}
	if fi, err := os.Lstat(filepath.Join(dst, "main.tf")); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Error("main.tf must be a real copy: Terrafy writes next to it")
	}
}
