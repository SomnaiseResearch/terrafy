package tf

import (
	"os"
	"path/filepath"
	"strings"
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
func TestFilterScannerResults(t *testing.T) {
	s, err := trivyReport([]byte(`{"Results":[{"Target":"a.tf","Misconfigurations":[{"ID":"AWS-001","Title":"public","CauseMetadata":{"StartLine":10,"Code":"secret"}}]}]}`))
	if err != nil || !strings.Contains(s, "a.tf:10") || strings.Contains(s, "secret") {
		t.Fatal(s, err)
	}
	if _, err := lintReport([]byte(`{"issues":[],"errors":[{}]}`)); err == nil {
		t.Fatal("ignored scanner error")
	}
}
