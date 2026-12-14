package tftools

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectHashIgnoresStateAndCaches(t *testing.T) {
	root := t.TempDir()
	write := func(rel, s string) {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.tf", `resource "aws_s3_bucket" "a" {}`)
	h1, ok := projectHash(root)
	if !ok {
		t.Fatal("small project not hashed")
	}
	write("terraform.tfstate", `{"version": 4}`)
	write(".terraform/providers/x", "binary")
	if h2, _ := projectHash(root); h2 != h1 {
		t.Error("state and .terraform changed the hash")
	}
	write("main.tf", `resource "aws_s3_bucket" "b" {}`)
	if h3, _ := projectHash(root); h3 == h1 {
		t.Error("a configuration change kept the hash")
	}
}
