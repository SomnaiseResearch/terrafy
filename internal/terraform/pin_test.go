package terraform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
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
	// A shallow clone takes a branch or tag name only, so a commit ref
	// loses depth; the subdirectory and the other parameters stay.
	for _, c := range []struct{ in, want, dropped string }{
		{"git::https://x/y.git?ref=v1", "git::https://x/y.git?ref=" + sha, ""},
		{"github.com/a/b", "github.com/a/b?ref=" + sha, ""},
		{"git::https://x/y.git?depth=1&ref=v1", "git::https://x/y.git?ref=" + sha, "depth=1"},
		{"git::https://x/y.git?depth=1", "git::https://x/y.git?ref=" + sha, "depth=1"},
		{"git::https://x/y.git//modules/vpc?ref=v1&depth=5&sshkey=a2V5", "git::https://x/y.git//modules/vpc?ref=" + sha + "&sshkey=a2V5", "depth=5"},
		{"git@github.com:acme/mods.git//vpc?depth=%31&ref=v3", "git@github.com:acme/mods.git//vpc?ref=" + sha, "depth=%31"},
		{"git::https://x/y.git?ref=v1&depth=0", "git::https://x/y.git?ref=" + sha + "&depth=0", ""},
		{"git::https://x/y.git?depth=all&ref=v1", "git::https://x/y.git?depth=all&ref=" + sha, ""},
	} {
		if got, dropped := withRef(c.in, sha); got != c.want || dropped != c.dropped {
			t.Errorf("withRef(%q) = %q, %q; want %q, %q", c.in, got, dropped, c.want, c.dropped)
		}
	}
}

// TestPinDropsDepthForCommits: a tag with depth is pinned to its commit
// without depth, and a source already on a commit with depth, which init
// rejects, loses the depth too. A commit without depth stays.
func TestPinDropsDepthForCommits(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	_, ws := writeTree(t, map[string]string{"main.tf": `module "tagged" {
  source = "git::https://example.com/mods.git//app?depth=1&ref=v1.2.0"
}

module "broken" {
  source = "git::https://example.com/mods.git//db?ref=` + sha + `&depth=1"
}

module "pinned" {
  source = "git::https://example.com/mods.git//net?ref=` + sha + `"
}
`})
	resolve := func(context.Context, string, string) (string, error) { return strings.Repeat("f", 40), nil }
	plan := PlanPins(context.Background(), ws, nil, resolve)
	if len(plan.Changes) != 2 || plan.Pinned != 1 {
		t.Fatalf("plan %+v", plan)
	}
	byModule := map[string]PinChange{}
	for _, c := range plan.Changes {
		byModule[c.Module] = c
	}
	if c := byModule["tagged"]; c.To != "git::https://example.com/mods.git//app?ref="+strings.Repeat("f", 40) ||
		c.Why != "ref v1.2.0 with depth=1" || !strings.HasPrefix(c.Note, "depth=1 removed") {
		t.Errorf("tagged %+v", c)
	}
	if c := byModule["broken"]; c.To != "git::https://example.com/mods.git//db?ref="+sha ||
		c.Why != "commit 0123456 with depth=1" || !strings.HasPrefix(c.Note, "depth=1 removed") {
		t.Errorf("broken %+v", c)
	}
}

// TestPinnedSourceInitializes pins a module from a local git repository,
// on an annotated tag with depth=1, and runs terraform init on the
// result; a commit with depth, as pinning wrote it before, fails. No
// network: the module has no providers. Needs git and terraform.
func TestPinnedSourceInitializes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file URLs of temporary directories")
	}
	for _, bin := range []string{"git", "terraform"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not installed")
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	t.Setenv("CHECKPOINT_DISABLE", "1")
	run := func(dir string, name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "app", "main.tf"), []byte("output \"name\" {\n  value = \"app\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-q", "-m", "app"}, {"tag", "-a", "v1.0.0", "-m", "v1"}} {
		if out, err := run(repo, "git", args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	head, err := run(repo, "git", "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	head = strings.TrimSpace(head)
	repoURL := "git::file://" + filepath.ToSlash(repo)
	call := func(source string) map[string]string {
		return map[string]string{"main.tf": "module \"app\" {\n  source = \"" + source + "\"\n}\n"}
	}

	// The rule: depth with a commit does not initialize.
	broken, _ := writeTree(t, call(repoURL+"//app?depth=1&ref="+head))
	if out, err := run(broken, "terraform", "init", "-input=false", "-no-color"); err == nil {
		t.Fatalf("init with depth and a commit succeeded:\n%s", out)
	}

	root, ws := writeTree(t, call(repoURL+"//app?depth=1&ref=v1.0.0"))
	plan := PlanPins(context.Background(), ws, nil, LsRemote)
	if len(plan.Changes) != 1 || plan.Changes[0].To != repoURL+"//app?ref="+head {
		t.Fatalf("plan %+v", plan)
	}
	if err := ApplyPins(root, plan.Changes); err != nil {
		t.Fatal(err)
	}
	if out, err := run(root, "terraform", "init", "-input=false", "-no-color"); err != nil {
		data, _ := os.ReadFile(filepath.Join(root, "main.tf"))
		t.Fatalf("init after pinning: %v\n%s\n%s", err, data, out)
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

// TestApplyPinsKeepsBlocksValid adds and replaces arguments in single-
// and multi-line module blocks, with comments around them: the result
// parses, has the layout terraform fmt gives it, and a second run changes
// nothing.
func TestApplyPinsKeepsBlocksValid(t *testing.T) {
	sha := strings.Repeat("f", 40)
	manifest := `{"Modules":[{"Key":"vpc","Source":"registry.terraform.io/terraform-aws-modules/vpc/aws","Version":"5.8.1","Dir":".terraform/modules/vpc"}]}`
	for _, c := range []struct{ name, in, want string }{
		{"single-line block",
			"module \"vpc\" { source = \"terraform-aws-modules/vpc/aws\" }\n",
			"module \"vpc\" {\n  source  = \"terraform-aws-modules/vpc/aws\"\n  version = \"5.8.1\" # was any version\n}\n"},
		{"single-line block with a comment after it",
			"locals {\n  a = 1\n}\n\nmodule \"vpc\" {source=\"terraform-aws-modules/vpc/aws\"} # the network\n",
			"locals {\n  a = 1\n}\n\nmodule \"vpc\" {\n  source  = \"terraform-aws-modules/vpc/aws\"\n  version = \"5.8.1\" # was any version\n} # the network\n"},
		{"multi-line block with comments",
			"module \"vpc\" {\n  # The shared network.\n  source = \"terraform-aws-modules/vpc/aws\" # public module\n\n  name = \"main\"\n}\n",
			"module \"vpc\" {\n  # The shared network.\n  source  = \"terraform-aws-modules/vpc/aws\" # public module\n  version = \"5.8.1\"                         # was any version\n\n  name = \"main\"\n}\n"},
		{"range with a comment of its own",
			"module \"vpc\" {\n  source  = \"terraform-aws-modules/vpc/aws\"\n  version = \"~> 5.0\" # keep in step with prod\n}\n",
			"module \"vpc\" {\n  source  = \"terraform-aws-modules/vpc/aws\"\n  version = \"5.8.1\" # keep in step with prod\n}\n"},
		{"single-line git source",
			"module \"app\" { source = \"git::https://example.com/app.git?ref=v1\" }\n",
			"module \"app\" { source = \"git::https://example.com/app.git?ref=" + sha + "\" }\n"},
		{"windows line ends",
			"module \"vpc\" {\r\n  source = \"terraform-aws-modules/vpc/aws\"\r\n}\r\n",
			"module \"vpc\" {\r\n  source  = \"terraform-aws-modules/vpc/aws\"\r\n  version = \"5.8.1\" # was any version\r\n}\r\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, ws := writeTree(t, map[string]string{"main.tf": c.in, ".terraform/modules/modules.json": manifest})
			resolve := func(context.Context, string, string) (string, error) { return sha, nil }
			plan := PlanPins(context.Background(), ws, nil, resolve)
			if len(plan.Changes) != 1 {
				t.Fatalf("plan %+v", plan)
			}
			if err := ApplyPins(root, plan.Changes); err != nil {
				t.Fatal(err)
			}
			got, _ := os.ReadFile(filepath.Join(root, "main.tf"))
			if string(got) != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
			if _, diags := hclsyntax.ParseConfig(got, "main.tf", hcl.InitialPos); diags.HasErrors() {
				t.Fatalf("does not parse: %s", diags.Error())
			}
			// terraform fmt would also align a comment after the block with
			// the one inside: not part of the block.
			if _, err := exec.LookPath("terraform"); err == nil && !strings.Contains(c.in, "\r") && !strings.Contains(c.name, "after it") {
				fmtCmd := exec.Command("terraform", "fmt", "-")
				fmtCmd.Stdin = bytes.NewReader(got)
				if out, err := fmtCmd.Output(); err == nil && !bytes.Equal(out, got) {
					t.Errorf("terraform fmt would change it to\n%s", out)
				}
			}
			ws, err := Scan(root)
			if err != nil {
				t.Fatal(err)
			}
			again := PlanPins(context.Background(), ws, nil, resolve)
			if len(again.Changes) != 0 || len(again.Skipped) != 0 || again.Pinned != 1 {
				t.Fatalf("second run %+v", again)
			}
			if err := ApplyPins(root, again.Changes); err != nil {
				t.Fatal(err)
			}
			if second, _ := os.ReadFile(filepath.Join(root, "main.tf")); !bytes.Equal(second, got) {
				t.Errorf("second run changed the file:\n%s", second)
			}
		})
	}
}

// TestApplyPinsWritesAllOrNothing: when one file cannot take its change,
// no file is written.
func TestApplyPinsWritesAllOrNothing(t *testing.T) {
	a := "module \"vpc\" {\n  source  = \"terraform-aws-modules/vpc/aws\"\n  version = \"~> 5.0\"\n}\n"
	root, _ := writeTree(t, map[string]string{"a/main.tf": a, "b/main.tf": "module \"other\" {\n  source = \"./x\"\n}\n"})
	err := ApplyPins(root, []PinChange{
		{File: "a/main.tf", Module: "vpc", Attr: "version", To: "5.8.1", Why: "versions ~> 5.0"},
		{File: "b/main.tf", Module: "gone", Attr: "version", To: "1.0.0", Why: "any version"},
	})
	if err == nil || !strings.Contains(err.Error(), `module "gone" would not have version = "1.0.0"`) || !strings.Contains(err.Error(), "no file was changed") {
		t.Fatalf("err %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a/main.tf")); string(got) != a {
		t.Errorf("a/main.tf changed:\n%s", got)
	}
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
	gaps, bad := LockGaps(ws, 4)
	if len(gaps) != 1 || gaps[0].File != "a/.terraform.lock.hcl" || len(gaps[0].Providers) != 1 || gaps[0].Providers[0] != "hashicorp/aws" {
		t.Errorf("gaps %+v", gaps)
	}
	if len(bad) != 0 {
		t.Errorf("errors %+v", bad)
	}
}

// TestLockGapsReportsDamagedFiles: a lock file that does not parse or
// whose hashes are not checksums is named with the line of each problem,
// never counted as fine and never a panic, whatever the hashes hold.
func TestLockGapsReportsDamagedFiles(t *testing.T) {
	lock := func(hashes string) string {
		return "provider \"registry.terraform.io/hashicorp/aws\" {\n  version = \"6.0.0\"\n  hashes = " + hashes + "\n}\n"
	}
	for _, c := range []struct {
		name, lock string
		problems   []string
	}{
		{"a number among checksums", lock("[\n    \"h1:aaaa\",\n    42,\n  ]"),
			[]string{`line 5: a hash is a number, not a string (provider "hashicorp/aws")`}},
		{"numbers only", lock("[1, 2]"),
			[]string{"line 3: a hash is a number, not a string", "line 3: a hash is a number, not a string"}},
		{"null and bool among checksums", lock("[\n    \"h1:aaaa\",\n    null,\n    \"zh:bbbb\",\n    true,\n  ]"),
			[]string{"line 5: a hash is null", "line 7: a hash is a bool, not a string"}},
		{"a nested list", lock(`[["h1:aaaa"]]`), []string{"line 3: a hash is a tuple, not a string"}},
		{"a reference", lock("[var.hash]"), []string{"line 3: a hash is not a literal string"}},
		{"no scheme", lock(`["aaaa"]`), []string{`line 3: hash "aaaa" does not start with a scheme such as h1:`}},
		{"a string instead of a list", lock(`"h1:aaaa"`), []string{"line 3: hashes is not a list"}},
		{"null instead of a list", lock("null"), []string{"line 3: hashes is not a list"}},
		{"truncated", "provider \"registry.terraform.io/hashicorp/aws\" {\n  version = \"6.0.0\"\n  hashes = [\n", []string{"line 4: "}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, ws := writeTree(t, map[string]string{"envs/prod/main.tf": "provider \"aws\" {}\n", "envs/prod/.terraform.lock.hcl": c.lock})
			gaps, bad := LockGaps(ws, 4)
			if len(gaps) != 0 || len(bad) != 1 || bad[0].File != "envs/prod/.terraform.lock.hcl" || len(bad[0].Problems) != len(c.problems) {
				t.Fatalf("gaps %+v, errors %+v", gaps, bad)
			}
			for i, want := range c.problems {
				if !strings.HasPrefix(bad[0].Problems[i], want) {
					t.Errorf("problem %d: %q, want %q", i, bad[0].Problems[i], want)
				}
			}
		})
	}

	// A healthy provider next to a damaged one still shows its gap, an
	// unknown scheme is a checksum, and a lock file that cannot be read
	// is an error too.
	_, ws := writeTree(t, map[string]string{
		"a/main.tf": "provider \"aws\" {}\n",
		"a/.terraform.lock.hcl": lock("[\"h1:aaaa\", 42]") +
			"provider \"registry.terraform.io/hashicorp/random\" {\n  version = \"3.7.0\"\n  hashes = [\"h1:bbbb\", \"zz:cccc\"]\n}\n",
		"b/main.tf":                       "provider \"aws\" {}\n",
		"b/.terraform.lock.hcl/readme.md": "a directory, not a file\n",
	})
	gaps, bad := LockGaps(ws, 4)
	if len(gaps) != 1 || gaps[0].File != "a/.terraform.lock.hcl" || strings.Join(gaps[0].Providers, ",") != "hashicorp/random" {
		t.Errorf("gaps %+v", gaps)
	}
	if len(bad) != 2 || bad[0].File != "a/.terraform.lock.hcl" || bad[1].File != "b/.terraform.lock.hcl" || len(bad[1].Problems) != 1 {
		t.Errorf("errors %+v", bad)
	}
}
