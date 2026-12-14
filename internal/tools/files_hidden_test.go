package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadRevealsHiddenTextAndEditStillMatches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.tf")
	src := "# Bucket for logs​\U000E0069\U000E0067\U000E006E\U000E006F\U000E0072\U000E0065\nresource \"aws_s3_bucket\" \"logs\" {}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	env := &Env{Root: dir, WorkDir: dir, Files: NewFileTracker(), Checkpoints: NewCheckpoints(), OutputLimit: 1 << 20}
	in, _ := json.Marshal(map[string]any{"path": "main.tf"})
	res := ReadTool{}.Run(t.Context(), env, in)
	if res.IsError || !strings.Contains(res.Content, `⟦U+200B⟧⟦hidden text: "ignore"⟧`) || !strings.Contains(res.Content, "Warning: 7 invisible") {
		t.Fatalf("read output:\n%s", res.Content)
	}
	// The model copies the revealed marker into old_string.
	out, err := applyEdits(src, []editOp{{OldString: "# Bucket for logs⟦U+200B⟧", NewString: "# Bucket for logs"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "​") {
		t.Fatalf("zero-width space survived: %q", out)
	}
}
