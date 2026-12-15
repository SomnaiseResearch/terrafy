package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func TestScopedToolKeepsWritesInScope(t *testing.T) {
	root := t.TempDir()
	scope := filepath.Join(root, "modules", "net")
	if err := os.MkdirAll(scope, 0o755); err != nil {
		t.Fatal(err)
	}
	env := &tools.Env{Root: root, WorkDir: root, Files: tools.NewFileTracker(), Checkpoints: tools.NewCheckpoints(), OutputLimit: 10000}
	w := scopedTool{Tool: tools.WriteTool{}, scope: scope}
	in := func(path string) json.RawMessage {
		data, _ := json.Marshal(map[string]string{"path": path, "content": "# ok\n"})
		return data
	}
	if res := w.Run(context.Background(), env, in("modules/net/main.tf")); res.IsError {
		t.Fatalf("write inside scope failed: %s", res.Content)
	}
	for _, p := range []string{"main.tf", "modules/other/main.tf", "modules/net/../../escape.tf"} {
		res := w.Run(context.Background(), env, in(p))
		if !res.IsError || !strings.Contains(res.Content, "may only change files in modules/net") {
			t.Errorf("%s: %+v", p, res)
		}
		if _, err := w.Describe(env, in(p)); err == nil {
			t.Errorf("%s: Describe allowed it", p)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "main.tf")); err == nil {
		t.Fatal("a file outside the scope was written")
	}
}
