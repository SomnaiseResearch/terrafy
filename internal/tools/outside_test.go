package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBashOutsidePaths(t *testing.T) {
	root := t.TempDir()
	allowed := t.TempDir()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	env := &Env{Root: root, WorkDir: root, Allowed: []string{allowed}}
	describe := func(cmd string) Action {
		t.Helper()
		in, _ := json.Marshal(map[string]string{"command": cmd})
		a, err := BashTool{}.Describe(env, in)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	for cmd, wantOutside := range map[string]bool{
		"grep -rn acme " + other:                    true,
		"ls " + other + "/*.json":                   true,
		"cat main.tf":                               false,
		"grep -rn \"/aws/lambda\" .":                false, // a pattern, not a path
		"terraform fmt -check > /dev/null":          false,
		"ls " + allowed:                             false,
		"find " + root + " -name '*.tf'":            false,
		"curl -s https://registry.terraform.io/v1/": false,
		"cat ../" + filepath.Base(other) + "/x":     false, // does not exist
	} {
		a := describe(cmd)
		if got := len(a.Outside) > 0; got != wantOutside {
			t.Errorf("%s: outside = %v (%v), want %v", cmd, got, a.Outside, wantOutside)
		}
		if wantOutside && (a.Risk < RiskNormal || !strings.Contains(strings.Join(a.Reasons, " "), "outside the project")) {
			t.Errorf("%s: risk %v reasons %v", cmd, a.Risk, a.Reasons)
		}
	}
}

func TestReadOutsideIsMarked(t *testing.T) {
	root := t.TempDir()
	env := &Env{Root: root, WorkDir: root}
	in, _ := json.Marshal(map[string]string{"path": "/etc/hosts"})
	a, err := ReadTool{}.Describe(env, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Outside) != 1 {
		t.Errorf("read outside the project not marked: %+v", a)
	}
}
