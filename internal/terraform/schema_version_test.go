package terraform

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCachedSchemaMeetsConstraint: without a lock file the schema check
// must use a cached version the module allows, not simply the newest.
func TestCachedSchemaMeetsConstraint(t *testing.T) {
	dir := t.TempDir()
	addr := "registry.terraform.io/hashicorp/aws"
	for _, v := range []string{"5.100.0", "6.20.0"} {
		p := filepath.Join(dir, filepath.FromSlash(addr), v+".json")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := &SchemaStore{CacheDir: dir, latest: map[string]string{}}
	if got := s.newestCached(addr, "~> 5.0"); got != "5.100.0" {
		t.Errorf("~> 5.0: %q, want 5.100.0", got)
	}
	if got := s.newestCached(addr, ""); got != "6.20.0" {
		t.Errorf("no constraint: %q, want 6.20.0", got)
	}
	if got := s.newestCached(addr, ">= 7.0"); got != "" {
		t.Errorf(">= 7.0: %q, want none", got)
	}
	s.latest[addr] = "6.20.0"
	if got := s.newestCached(addr, "~> 5.0"); got != "5.100.0" {
		t.Errorf("a remembered 6.x must not satisfy ~> 5.0: %q", got)
	}
}

func TestIsOverrideFile(t *testing.T) {
	for name, want := range map[string]bool{"override.tf": true, "dev_override.tf.json": true, "main.tf": false, "overrides.tf": false} {
		if IsOverrideFile(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}
