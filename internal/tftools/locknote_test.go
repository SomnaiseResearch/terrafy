package tftools

import (
	"strings"
	"testing"
)

// TestLockNote: the warning terraform prints for a lock file with one
// platform's checksums becomes a short note with the command that fixes
// it; other init output adds nothing.
func TestLockNote(t *testing.T) {
	out := "Initializing provider plugins...\n╷\n│ Warning: Incomplete lock file information for providers\n│\n│ Due to your customized provider installation methods, Terraform was forced to calculate lock file checksums locally"
	note, ok := lockNote(out)
	if !ok || !strings.Contains(note, "fails its checksum check") || !strings.Contains(note, "-platform=linux_amd64") {
		t.Fatalf("note %q", note)
	}
	if _, ok := lockNote("Terraform has been successfully initialized!"); ok {
		t.Fatal("a clean init got a note")
	}
}
