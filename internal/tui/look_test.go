package tui

import (
	"os"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestBlastBarWidthAndShares(t *testing.T) {
	bar := blastBar(6, 2, 1, 1, 40)
	if w := lipgloss.Width(bar); w != 40 {
		t.Fatalf("width %d", w)
	}
	if blastBar(0, 0, 0, 0, 40) != "" {
		t.Fatal("empty plan drew a bar")
	}
	// A single delete among many creates is still visible.
	if !strings.Contains(blastBar(500, 0, 0, 1, 40), "█") {
		t.Fatal("no bar")
	}
}

func TestCodeDiffNumbersLines(t *testing.T) {
	d := "--- a/main.tf\n+++ b/main.tf\n@@ -1,2 +1,3 @@\n resource \"x\" \"y\" {\n+  name = \"a\"\n }\n"
	out := renderCodeDiff(d, 100, 40)
	if os.Getenv("TERRAFY_SHOW") != "" {
		t.Log("\n" + out)
	}
	for _, want := range []string{"1", "2", "3", "name"} {
		if !strings.Contains(out, want) {
			t.Errorf("diff lacks %q", want)
		}
	}
}
