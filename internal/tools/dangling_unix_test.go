//go:build unix

package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDanglingSymlinkIsOutside: writing through a symlink whose target
// does not exist yet creates the target, so it must count as outside the
// project when the target is.
func TestDanglingSymlinkIsOutside(t *testing.T) {
	root := t.TempDir()
	elsewhere := t.TempDir()
	if err := os.Symlink(filepath.Join(elsewhere, "LaunchAgents", "evil.plist"), filepath.Join(root, "notes.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(elsewhere, "nowhere"), filepath.Join(root, "gen")); err != nil {
		t.Fatal(err)
	}
	env := &Env{Root: root, WorkDir: root}
	for _, p := range []string{"notes.md", "gen/main.tf"} {
		if _, inside := env.Resolve(p); inside {
			t.Errorf("%s: a dangling symlink out of the project counts as inside", p)
		}
	}
	if _, inside := env.Resolve("modules/new/main.tf"); !inside {
		t.Error("a new file in a new directory of the project counts as outside")
	}
}
