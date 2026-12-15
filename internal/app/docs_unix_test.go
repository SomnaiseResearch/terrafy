//go:build unix

package app

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestReadProjectDocsStaysInProject: instruction files go to the model
// provider with the system prompt, so a link out of the project, a
// protected file or a pipe must not be read.
func TestReadProjectDocsStaysInProject(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "credentials")
	if err := os.WriteFile(outside, []byte("aws_secret_access_key = SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "TERRAFY.md"), []byte("Use for_each."), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("TOKEN=SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "CLAUDE.md"), 0o644); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("x", maxProjectDoc+100)
	if err := os.WriteFile(filepath.Join(root, "BIG.md"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	protected := func(p string) bool { return filepath.Base(p) == ".env" }
	names := []string{"TERRAFY.md", "AGENTS.md", "CLAUDE.md", ".env", "../" + filepath.Base(filepath.Dir(outside)) + "/credentials", outside, "BIG.md"}
	docs := readProjectDocs(root, names, protected)
	var got []string
	for _, d := range docs {
		got = append(got, d.Name)
		if strings.Contains(d.Content, "SECRET") {
			t.Errorf("%s: a secret reached the prompt", d.Name)
		}
		if d.Name == "BIG.md" && len(d.Content) > maxProjectDoc+100 {
			t.Errorf("BIG.md was not capped: %d bytes", len(d.Content))
		}
	}
	if strings.Join(got, " ") != "TERRAFY.md BIG.md" {
		t.Errorf("read %v, want TERRAFY.md and BIG.md", got)
	}
}
