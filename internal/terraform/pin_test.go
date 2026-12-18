package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestGitSource(t *testing.T) {
	for _, c := range []struct{ src, url, ref string }{
		{"git::https://github.com/acme/mods.git//vpc?ref=v1.2.0", "https://github.com/acme/mods.git", "v1.2.0"},
		{"git::https://example.com/vpc.git?depth=1&ref=main", "https://example.com/vpc.git", "main"},
		{"github.com/acme/terraform-vpc", "https://github.com/acme/terraform-vpc.git", ""},
		{"github.com/acme/mods//modules/vpc?ref=v2", "https://github.com/acme/mods.git", "v2"},
		{"git::ssh://git@github.com/acme/mods.git?ref=v1", "ssh://git@github.com/acme/mods.git", "v1"},
		{"git@github.com:acme/mods.git//vpc?ref=v3", "git@github.com:acme/mods.git", "v3"},
	} {
		u, ref, ok := gitSource(c.src)
		if !ok || u != c.url || ref != c.ref {
			t.Errorf("gitSource(%q) = %q %q %v", c.src, u, ref, ok)
		}
	}
	if _, _, ok := gitSource("terraform-aws-modules/vpc/aws"); ok {
		t.Error("a registry source is not git")
	}
	sha := strings.Repeat("a", 40)
	for in, want := range map[string]string{
		"git::https://x/y.git?ref=v1":         "git::https://x/y.git?ref=" + sha,
		"git::https://x/y.git?depth=1&ref=v1": "git::https://x/y.git?depth=1&ref=" + sha,
		"github.com/a/b":                      "github.com/a/b?ref=" + sha,
		"git::https://x/y.git?depth=1":        "git::https://x/y.git?depth=1&ref=" + sha,
	} {
		if got := withRef(in, sha); got != want {
			t.Errorf("withRef(%q) = %q", in, got)
		}
	}
}

func TestNewestMatching(t *testing.T) {
	vs := []string{"4.9.0", "5.0.0", "5.8.1", "5.10.0", "6.0.0", "6.1.0-beta1"}
	for constraint, want := range map[string]string{"~> 5.0": "5.10.0", ">= 5.0, < 6.0": "5.10.0", "": "6.0.0", "~> 7.0": ""} {
		if got := newestMatching(vs, constraint); got != want {
			t.Errorf("newestMatching(%q) = %q, want %q", constraint, got, want)
		}
	}
}

// TestPinWorkspace pins a root module's git tag and registry range,
// keeps a child module's range and a pinned commit, and rewrites the
// file with comments that say what each followed.
func TestPinWorkspace(t *testing.T) {
	root := t.TempDir()
	sha := "0123456789abcdef0123456789abcdef01234567"
	files := map[string]string{
		"envs/prod/main.tf": `provider "aws" {
  region = "eu-central-1"
}

module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "~> 5.0"
}

module "app" {
  source = "git::https://github.com/acme/mods.git//app?ref=v1.2.0"
}

module "pinned" {
  source = "git::https://github.com/acme/mods.git//db?ref=` + sha + `"
}

module "local" {
  source = "../../modules/net"
}

module "gone" {
  source = "git::https://github.com/acme/missing.git?ref=v9"
}
`,
		"modules/net/main.tf": `module "inner" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "~> 5.0"
}
`,
		"envs/prod/.terraform/modules/modules.json": `{"Modules":[{"Key":"","Source":"","Dir":"."},{"Key":"vpc","Source":"registry.terraform.io/terraform-aws-modules/vpc/aws","Version":"5.8.1","Dir":".terraform/modules/vpc"}]}`,
	}
	for n, body := range files {
		p := filepath.Join(root, n)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(_ context.Context, url, ref string) (string, error) {
		if strings.Contains(url, "missing") {
			return "", errors.New("repository not found")
		}
		if url != "https://github.com/acme/mods.git" || ref != "v1.2.0" {
			t.Errorf("resolve %q %q", url, ref)
		}
		return strings.Repeat("f", 40), nil
	}
	plan := PlanPins(context.Background(), ws, nil, resolve)
	if len(plan.Changes) != 2 || plan.Pinned != 1 || len(plan.Skipped) != 1 || !strings.Contains(plan.Skipped[0], "repository not found") {
		t.Fatalf("plan %+v", plan)
	}
	if c := plan.Changes[0]; c.Module != "vpc" || c.To != "5.8.1" || c.Why != "versions ~> 5.0" || c.Line != 5 {
		t.Errorf("registry change %+v", c)
	}
	if err := ApplyPins(root, plan.Changes); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(root, "envs/prod/main.tf"))
	got := string(data)
	for _, want := range []string{
		`version = "5.8.1" # was versions ~> 5.0`,
		`source = "git::https://github.com/acme/mods.git//app?ref=` + strings.Repeat("f", 40) + `" # was ref v1.2.0`,
		`?ref=` + sha + `"` + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	child, _ := os.ReadFile(filepath.Join(root, "modules/net/main.tf"))
	if !strings.Contains(string(child), `version = "~> 5.0"`) {
		t.Errorf("a child module keeps its range:\n%s", child)
	}
}

// writeTree writes files below a new directory and scans it.
func writeTree(t *testing.T, files map[string]string) (string, *Workspace) {
	t.Helper()
	root := t.TempDir()
	for n, body := range files {
		p := filepath.Join(root, n)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	return root, ws
}

// moduleVersionsRegistry answers module version lists and counts the
// requests by path.
func moduleVersionsRegistry(t *testing.T, versions map[string][]string) (*Registry, map[string]int) {
	t.Helper()
	asked := map[string]int{}
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path]++
		mu.Unlock()
		vs, ok := versions[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/modules/"), "/versions")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		var list []map[string]string
		for _, v := range vs {
			list = append(list, map[string]string{"version": v})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"modules": []any{map[string]any{"versions": list}}})
	}))
	t.Cleanup(srv.Close)
	reg := NewRegistry(t.TempDir(), "test")
	reg.BaseURL = srv.URL
	return reg, asked
}

// TestPinInstalledVersionMustMatch: the version init installed is used
// only while the module call names the same module and a constraint that
// version meets. A stale entry is resolved again in the registry, or the
// module is left unchanged with the reason.
func TestPinInstalledVersionMustMatch(t *testing.T) {
	manifest := `{"Modules":[{"Key":"","Source":"","Dir":"."},` +
		`{"Key":"vpc","Source":"registry.terraform.io/terraform-aws-modules/vpc/aws","Version":"5.8.1","Dir":".terraform/modules/vpc"}]}`
	call := func(source, version string) map[string]string {
		return map[string]string{
			"main.tf":                         "module \"vpc\" {\n  source  = \"" + source + "\"\n  version = \"" + version + "\"\n}\n",
			".terraform/modules/modules.json": manifest,
		}
	}
	reg, asked := moduleVersionsRegistry(t, map[string][]string{
		"terraform-aws-modules/vpc/aws": {"5.8.1", "5.9.0", "6.0.0", "6.2.0", "7.0.0"},
		"acme/vpc/aws":                  {"5.0.0", "5.1.0"},
	})
	ctx := context.Background()

	// A valid cache hit needs no registry.
	_, ws := writeTree(t, call("terraform-aws-modules/vpc/aws", "~> 5.0"))
	plan := PlanPins(ctx, ws, reg, nil)
	if len(plan.Changes) != 1 || plan.Changes[0].To != "5.8.1" || len(asked) != 0 {
		t.Fatalf("valid cache hit: %+v, registry asked %v", plan, asked)
	}

	// The constraint moved past the installed version: the registry
	// answers, and the old version is not written.
	_, ws = writeTree(t, call("terraform-aws-modules/vpc/aws", "~> 6.0"))
	plan = PlanPins(ctx, ws, reg, nil)
	if len(plan.Changes) != 1 || plan.Changes[0].To != "6.2.0" || len(plan.Skipped) != 0 {
		t.Fatalf("outdated version: %+v", plan)
	}

	// The call names another module now: its own versions count.
	_, ws = writeTree(t, call("acme/vpc/aws", "~> 5.0"))
	plan = PlanPins(ctx, ws, reg, nil)
	if len(plan.Changes) != 1 || plan.Changes[0].To != "5.1.0" {
		t.Fatalf("changed source: %+v", plan)
	}

	// Without a registry answer the module stays as it is, and the
	// reason names the stale entry.
	_, ws = writeTree(t, call("terraform-aws-modules/vpc/aws", "~> 6.0"))
	plan = PlanPins(ctx, ws, nil, nil)
	if len(plan.Changes) != 0 || len(plan.Skipped) != 1 ||
		!strings.Contains(plan.Skipped[0], `no registry to ask (init installed version 5.8.1, which does not match "~> 6.0"; run terraform init again)`) {
		t.Fatalf("outdated version without registry: %+v", plan)
	}
	_, ws = writeTree(t, call("acme/vpc/aws", "~> 5.0"))
	plan = PlanPins(ctx, ws, nil, nil)
	if len(plan.Changes) != 0 || len(plan.Skipped) != 1 ||
		!strings.Contains(plan.Skipped[0], `init installed it from "registry.terraform.io/terraform-aws-modules/vpc/aws", not from "acme/vpc/aws"`) {
		t.Fatalf("changed source without registry: %+v", plan)
	}
	_, ws = writeTree(t, call("unknown/vpc/aws", "~> 5.0"))
	plan = PlanPins(ctx, ws, reg, nil)
	if len(plan.Changes) != 0 || len(plan.Skipped) != 1 || !strings.Contains(plan.Skipped[0], "(init installed it from") {
		t.Fatalf("registry error with a stale entry: %+v", plan)
	}

	for _, c := range []struct {
		installed, call string
		same            bool
	}{
		{"registry.terraform.io/terraform-aws-modules/vpc/aws", "terraform-aws-modules/vpc/aws", true},
		{"registry.terraform.io/Terraform-AWS-Modules/VPC/aws", "terraform-aws-modules/vpc/aws", true},
		{"registry.terraform.io/terraform-aws-modules/iam/aws//modules/iam-role", "terraform-aws-modules/iam/aws//modules/iam-role", true},
		{"registry.terraform.io/terraform-aws-modules/iam/aws//modules/iam-user", "terraform-aws-modules/iam/aws//modules/iam-role", false},
		{"registry.terraform.io/terraform-aws-modules/vpc/aws", "acme/vpc/aws", false},
		{"", "terraform-aws-modules/vpc/aws", false},
	} {
		if got := sameRegistrySource(c.installed, c.call); got != c.same {
			t.Errorf("sameRegistrySource(%q, %q) = %v", c.installed, c.call, got)
		}
	}
}

func TestLockGaps(t *testing.T) {
	root := t.TempDir()
	write := func(n, body string) {
		p := filepath.Join(root, n)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a/main.tf", "provider \"aws\" {}\n")
	write("a/.terraform.lock.hcl", `provider "registry.terraform.io/hashicorp/aws" {
  version = "6.0.0"
  hashes = [
    "h1:aaaa",
  ]
}
provider "registry.terraform.io/hashicorp/random" {
  version = "3.7.0"
  hashes = [
    "h1:bbbb",
    "zh:cccc",
  ]
}
`)
	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	gaps := LockGaps(ws, 4)
	if len(gaps) != 1 || gaps[0].File != "a/.terraform.lock.hcl" || len(gaps[0].Providers) != 1 || gaps[0].Providers[0] != "hashicorp/aws" {
		t.Errorf("gaps %+v", gaps)
	}
}
