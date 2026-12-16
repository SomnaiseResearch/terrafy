package terraform

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTerraform writes a script that reports version v the way
// terraform version -json does.
func fakeTerraform(t *testing.T, dir, v string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "terraform")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho '{\"terraform_version\":\""+v+"\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProjectRequirement(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("envs/prod/main.tf", "terraform {\n  required_version = \"~> 1.5.0\"\n}\n")
	write("modules/q/main.tf", "terraform {\n  required_version = \">= 1.3\"\n}\n")
	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	req := ProjectRequirement(ws)
	if len(req.Constraints) != 2 || req.Pinned != "" {
		t.Fatalf("%+v", req)
	}
	if ok, why := req.Allows("1.13.1"); ok || why != `required_version "~> 1.5.0" in envs/prod` {
		t.Errorf("1.13.1: %v %s", ok, why)
	}
	if ok, _ := req.Allows("1.5.7"); !ok {
		t.Error("1.5.7 refused")
	}
	write(".terraform-version", "1.5.6\n")
	req = ProjectRequirement(ws)
	if req.Pinned != "1.5.6" {
		t.Fatalf("pinned %+v", req)
	}
	if ok, why := req.Allows("1.5.7"); ok || !strings.Contains(why, "pins 1.5.6") {
		t.Errorf("1.5.7 against the pin: %v %s", ok, why)
	}
}

// TestEnsureTerraformUsesTheCache: a cached version that meets the
// requirement is used without any download; the installed one is kept
// when it fits.
func TestEnsureTerraformUsesTheCache(t *testing.T) {
	cache := t.TempDir()
	fakeTerraform(t, filepath.Join(cache, "1.5.7"), "1.5.7")
	fakeTerraform(t, filepath.Join(cache, "1.4.0"), "1.4.0")
	have := &Binary{Path: fakeTerraform(t, t.TempDir(), "1.13.1"), Name: "terraform", Version: "1.13.1"}
	req := Requirement{Constraints: []VersionConstraint{{Module: "envs/prod", Constraint: "~> 1.5.0"}}}
	b, note, err := EnsureTerraform(context.Background(), have, req, cache)
	if err != nil || b.Version != "1.5.7" || !strings.Contains(note, `required_version "~> 1.5.0" in envs/prod does not allow the installed 1.13.1`) {
		t.Fatalf("%+v %q %v", b, note, err)
	}
	ok := Requirement{Constraints: []VersionConstraint{{Module: ".", Constraint: ">= 1.6"}}}
	if b, note, _ := EnsureTerraform(context.Background(), have, ok, cache); b != have || note != "" {
		t.Fatalf("a fitting binary was replaced: %+v %q", b, note)
	}
	tofu := &Binary{Path: "tofu", Name: "tofu", Version: "1.9.0"}
	if b, _, _ := EnsureTerraform(context.Background(), tofu, req, cache); b != tofu {
		t.Fatal("OpenTofu was replaced")
	}
}

// TestEnsureTerraformDownloads installs a release for real; it needs the
// network: TERRAFY_INSTALL_IT=1.
func TestEnsureTerraformDownloads(t *testing.T) {
	if os.Getenv("TERRAFY_INSTALL_IT") == "" {
		t.Skip("set TERRAFY_INSTALL_IT=1 to download a Terraform release")
	}
	cache := t.TempDir()
	req := Requirement{Constraints: []VersionConstraint{{Module: "envs/prod", Constraint: "~> 1.5.0"}}}
	b, note, err := EnsureTerraform(context.Background(), nil, req, cache)
	if err != nil || b == nil || !strings.HasPrefix(b.Version, "1.5.") || !strings.Contains(note, "signature verified") {
		t.Fatalf("%+v %q %v", b, note, err)
	}
	if _, err := os.Stat(filepath.Join(cache, b.Version, "terraform")); err != nil {
		t.Fatalf("not in the cache: %v", err)
	}
	t.Logf("%s", note)
}
