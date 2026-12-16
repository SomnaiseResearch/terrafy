package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestDiffToolNeedsTerraform: without a binary the tool says so instead of
// failing later, and its action runs programs in a scratch copy.
func TestDiffToolNeedsTerraform(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("resource \"terraform_data\" \"a\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Root: root, Runner: &terraform.Runner{}}
	env := &tools.Env{Root: root, WorkDir: root}
	a, err := DiffTool{E: e}.Describe(env, json.RawMessage(`{}`))
	if err != nil || a.Kind != tools.KindExecute || a.Risk != tools.RiskNormal {
		t.Fatalf("action %+v, %v", a, err)
	}
	res := DiffTool{E: e}.Run(context.Background(), env, json.RawMessage(`{}`))
	if !res.IsError || !strings.Contains(res.Content, "terraform") {
		t.Fatalf("result %+v", res)
	}
}
