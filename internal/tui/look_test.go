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

func TestAttachMentions(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(dir+"/main.tf", []byte("resource \"x\" \"y\" {}\n"), 0o644)
	_ = os.WriteFile(dir+"/terraform.tfstate", []byte("{\"secret\": 1}"), 0o644)
	out, att, _ := attachMentions("explain @main.tf and @terraform.tfstate, and @missing.tf", dir, func(p string) bool {
		return strings.HasSuffix(p, ".tfstate")
	})
	if len(att) != 1 || att[0] != "main.tf" {
		t.Fatalf("attached %v", att)
	}
	if !strings.Contains(out, `<file path="main.tf">`) || strings.Contains(out, "secret") {
		t.Fatalf("prompt:\n%s", out)
	}
}

func TestDisplayPath(t *testing.T) {
	home, _ := os.UserHomeDir()
	if got := displayPath(home+"/work/infra", 80); got != "~/work/infra" {
		t.Errorf("home: %q", got)
	}
	long := "/private/tmp/claude-501/s/506894812774/scratchpad/vhs/web"
	if got := displayPath(long, 40); got != "/private/tmp/…/vhs/web" {
		t.Errorf("long: %q", got)
	}
	if got := displayPath("/srv/infra", 40); got != "/srv/infra" {
		t.Errorf("short: %q", got)
	}
}
