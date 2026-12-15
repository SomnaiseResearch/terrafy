package tools

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

var png1x1 = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0, 0x90, 0x77, 0x53, 0xde,
	0, 0, 0, 12, 'I', 'D', 'A', 'T', 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0, 0, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d, 0xb0,
	0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}

// TestReadShowsImages: reading a diagram returns it as an image for the
// model instead of refusing a binary file; an image over 5 MB is refused.
func TestReadShowsImages(t *testing.T) {
	dir := t.TempDir()
	env := &Env{Root: dir, WorkDir: dir, Files: NewFileTracker(), Checkpoints: NewCheckpoints(), OutputLimit: 1 << 20}
	if err := os.WriteFile(filepath.Join(dir, "diagram.png"), png1x1, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "huge.png"), append(append([]byte{}, png1x1...), bytes.Repeat([]byte{0}, llm.MaxImage)...), 0o644); err != nil {
		t.Fatal(err)
	}
	read := func(path string) *Result {
		raw, _ := json.Marshal(map[string]any{"path": path})
		return ReadTool{}.Run(t.Context(), env, raw)
	}
	res := read("diagram.png")
	if res.IsError || len(res.Images) != 1 || res.Images[0].MediaType != "image/png" || !strings.Contains(res.Content, "is an image") {
		t.Fatalf("diagram: %+v", res)
	}
	if res := read("huge.png"); !res.IsError || len(res.Images) != 0 || !strings.Contains(res.Content, "over 5 MB") {
		t.Fatalf("huge: %+v", res)
	}
}
