package terraform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMapSaysOneModule: one module with one resource is "1 Terraform
// module, 1 resource".
func TestMapSaysOneModule(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("resource \"aws_s3_bucket\" \"b\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := ws.Map(0); !strings.HasPrefix(got, "1 Terraform module, 1 resource.\n") {
		t.Fatalf("got %q", got)
	}
}
