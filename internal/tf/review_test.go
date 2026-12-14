package tf

import (
	"os"
	"path/filepath"

	"testing"
)

func TestRefuseApply(t *testing.T) {
	dir := t.TempDir()
	for _, test := range []string{`run "a" {}`, `run "a" { command = apply }`, `run "a" { command = plan }
run "b" { command = apply }`} {
		if err := os.WriteFile(filepath.Join(dir, "x.tftest.hcl"), []byte(test), 0600); err != nil {
			t.Fatal(err)
		}
		if planOnly(dir) == nil {
			t.Fatal(test)
		}
	}
}
