package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSnapshotTree keeps the Terraform files of the project as the turn
// finds them, without caches, and only those.
func TestSnapshotTree(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"main.tf":                        "a",
		"envs/prod/terraform.tfvars":     "b",
		"modules/x/x.tf.json":            "{}",
		".terraform.lock.hcl":            "lock",
		"README.md":                      "not terraform",
		".terraform/modules/m/main.tf":   "cache",
		"tests/x.tftest.hcl":             "test",
		"node_modules/pkg/fake.tf":       "no",
		"envs/prod/.terraform/x/main.tf": "cache",
	} {
		p := filepath.Join(root, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := NewCheckpoints()
	if _, ok := c.Tree(); ok {
		t.Fatal("no snapshot yet")
	}
	c.BeginTurn()
	c.SnapshotTree(root)
	tree, ok := c.Tree()
	if !ok {
		t.Fatal("no snapshot")
	}
	var names []string
	for p := range tree {
		rel, _ := filepath.Rel(root, p)
		names = append(names, filepath.ToSlash(rel))
	}
	got := strings.Join(sorted(names), ",")
	if got != ".terraform.lock.hcl,envs/prod/terraform.tfvars,main.tf,modules/x/x.tf.json,tests/x.tftest.hcl" {
		t.Errorf("snapshot: %s", got)
	}
	// The snapshot is a copy: changing it changes nothing.
	tree[filepath.Join(root, "main.tf")] = []byte("changed")
	if again, _ := c.Tree(); string(again[filepath.Join(root, "main.tf")]) != "a" {
		t.Error("Tree returned the store itself")
	}
}

func sorted(s []string) []string {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
	return s
}
