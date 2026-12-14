package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProposal(t *testing.T) {
	dir := t.TempDir()
	p, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "external")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../a.tf", ".git/a.tf", "/a.tf", "foo/.terraform/a.tf", "secrets.tfvars", "external/main.tf", "a.tfstate", "plan.json", "./a.tf"} {
		if _, err := p.Propose(bad, "", "bad"); err == nil {
			t.Fatal(bad)
		}
	}
	name := "modules/x/main.tf"
	c, err := p.Propose(name, "", "locals { x=1 }")
	if err != nil {
		t.Fatal(err)
	}
	p.Pending[name] = c
	if !strings.Contains(p.Diff(), "x = 1") {
		t.Fatal(p.Diff())
	}
	if _, err := p.Root.Stat(name); err == nil {
		t.Fatal("proposal persisted")
	}
	if err := p.Save(); err != nil {
		t.Fatal(err)
	}
	c, err = p.Propose(name, "1", "2")
	if err != nil {
		t.Fatal(err)
	}
	p.Pending[name] = c
	if err = p.Root.WriteFile(name, []byte("external edit"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = p.Save(); err == nil {
		t.Fatal("overwrote concurrent edit")
	}
}
