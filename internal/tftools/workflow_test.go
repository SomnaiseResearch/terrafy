package tftools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostWriteChecksWorkflows: writing a workflow gets the CI check in
// the tool result; other YAML gets nothing.
func TestPostWriteChecksWorkflows(t *testing.T) {
	dir := t.TempDir()
	wf := filepath.Join(dir, ".github", "workflows", "tf.yml")
	if err := os.MkdirAll(filepath.Dir(wf), 0o755); err != nil {
		t.Fatal(err)
	}
	src := "on: pull_request\njobs:\n  plan:\n    runs-on: ubuntu-24.04\n    steps:\n      - uses: actions/checkout@v4\n"
	if err := os.WriteFile(wf, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &Engine{}
	notes := e.PostWrite(context.Background(), wf)
	if !strings.Contains(notes, "line 6: high TFY-CI-001") || !strings.Contains(notes, "TFY-CI-006") {
		t.Fatalf("notes: %q", notes)
	}
	other := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(other, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if notes := e.PostWrite(context.Background(), other); notes != "" {
		t.Fatalf("a non-workflow file got notes: %q", notes)
	}
}
