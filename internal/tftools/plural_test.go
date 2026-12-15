package tftools

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestMapSummarySaysOneModule: the map of a project with one module is
// summarized as "1 module".
func TestMapSummarySaysOneModule(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("resource \"aws_s3_bucket\" \"b\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tool := MapTool{E: NewEngine(root, t.TempDir(), config.Defaults(), nil)}
	res := tool.Run(context.Background(), &tools.Env{Root: root, WorkDir: root}, []byte(`{}`))
	if res.IsError || res.Summary != "1 module" {
		t.Fatalf("%+v", res)
	}
}
