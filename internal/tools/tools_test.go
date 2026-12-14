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
