package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terra/internal/project"
)

func TestPermissionsAndGuards(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	kit := Kit{Project: p}
	if out := kit.Call(t.Context(), "shell", `{"command":"touch touched"}`); !strings.Contains(out, "declined") {
		t.Fatal(out)
	}
	if _, err := p.Root.Stat("touched"); err == nil {
		t.Fatal("command executed")
	}
	for _, bad := range []string{`resource "aws_db_instance" "prod" { publicly_accessible = true }`, `variable "password" { default = "synthetic" }`, "foo {"} {
		if _, err := kit.Edit("stage", map[string]string{"path": "main.tf", "new": bad}); err == nil || len(p.Pending) != 0 {
			t.Fatal(bad)
		}
	}
	if err := p.Root.WriteFile("main.tf", []byte(`variable "db_password" { default="synthetic" }`), 0600); err != nil {
		t.Fatal(err)
	}
	if out := kit.Call(t.Context(), "read", `{"path":"main.tf"}`); strings.Contains(out, "synthetic") {
		t.Fatal(out)
	}
	kit.Approve = func(a, d string) bool { return strings.HasPrefix(a, "Run on host") }
	if out := kit.Call(t.Context(), "shell", `{"command":"echo private"}`); !strings.Contains(out, "withheld") {
		t.Fatal(out)
	}
}
func TestCloudProjection(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "aws"), []byte("#!/bin/sh\necho '{\"account\":\"123\",\"secret\":\"masked\"}'"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	got, err := Cloud(t.Context(), "aws")
	if err != nil || !strings.Contains(got, "123") || strings.Contains(got, "masked") {
		t.Fatal(got, err)
	}
}
func TestResourceBuilder(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	kit := Kit{Project: p}
	got := kit.Call(t.Context(), "create_resource", `{"path":"main.tf","type":"terraform_data","label":"marker","attributes":{"input":"hello"}}`)
	if !strings.Contains(p.Diff(), `input = "hello"`) {
		t.Fatal(got, p.Diff())
	}
	got = kit.Call(t.Context(), "create_resource", `{"path":"main.tf","type":"aws_db_instance","label":"prod","attributes":{"publicly_accessible":true}}`)
	if !strings.Contains(got, "AWS04") || strings.Contains(p.Diff(), "aws_db") {
		t.Fatal(got, p.Diff())
	}
}
func TestLocalPolicyProjection(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	raw := `{"format_version":"1.0","resource_changes":[{"type":"aws_db_instance","change":{"actions":["create"],"after":{"password":"privatevalue","publicly_accessible":true}}}]}`
	if err := p.Root.WriteFile("proposed.json", []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	kit := Kit{Project: p, Approve: func(string, string) bool { return true }}
	got := kit.Call(t.Context(), "plan_policy", `{"path":"proposed.json"}`)
	if strings.Contains(got, "privatevalue") || !strings.Contains(got, "3.2.3") {
		t.Fatal(got)
	}
	if _, err := p.Read("proposed.json"); err == nil {
		t.Fatal("plan available via source reader")
	}
}
func TestFreshDenialPreservesValidation(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	kit := Kit{Project: p, Verdict: "Root validated", Revision: 1, Checked: 1}
	if !strings.Contains(kit.Call(t.Context(), "verify_fresh", "{}"), "declined") || kit.Verdict != "Root validated" {
		t.Fatal("declining a second check erased validation")
	}
}

func TestSnapshotRestrictions(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	for _, name := range []string{"go.mod", ".env", "private.tfvars", "plan.json", "state.tfstate", "Makefile"} {
		if err := p.Root.WriteFile(name, []byte("before"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	kit := Kit{Project: p}
	if out := kit.Call(t.Context(), "run_tests", `{"command":"echo failed"}`); !strings.Contains(out, "declined") {
		t.Fatal(out)
	}
	kit.Approve = func(_, _ string) bool { return true }
	out := kit.Call(t.Context(), "run_tests", `{"command":"test -f go.mod && test -f Makefile && test ! -f .env && test ! -f private.tfvars && test ! -f plan.json && test ! -f state.tfstate && echo changed > go.mod"}`)
	if !strings.Contains(out, "exit 0") {
		t.Fatal(out)
	}
	if data, err := p.Root.ReadFile("go.mod"); err != nil || string(data) != "before" {
		t.Fatal("snapshot writes reached the original")
	}
	if _, err := kit.Edit("stage", map[string]string{"path": "go.mod", "old": "before", "new": "proposed"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Root.WriteFile("go.mod", []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if out := kit.Call(t.Context(), "run_tests", `{"command":"echo test"}`); !strings.Contains(out, "changed on disk") {
		t.Fatal(out)
	}
}
