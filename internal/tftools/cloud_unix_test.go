//go:build !windows

package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestCloudContextWithoutCredentials: missing credentials are a fact about
// the machine, not a failed tool. As a red error they looked like a mistake
// of the user, who needs no credentials for the sandbox.
func TestCloudContextWithoutCredentials(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\necho 'Unable to locate credentials. You can configure credentials by running \"aws configure\".' >&2\nexit 253\n"
	if err := os.WriteFile(filepath.Join(bin, "aws"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := t.TempDir()
	tool := CloudTool{E: &Engine{Cfg: config.Defaults()}}
	res := tool.Run(context.Background(), &tools.Env{Root: root, WorkDir: root}, json.RawMessage(`{"cloud":"aws","op":"identity"}`))
	if res.IsError || !strings.Contains(res.Content, "No usable AWS credentials") || !strings.Contains(res.Content, "sandbox") {
		t.Fatalf("error %v: %s", res.IsError, res.Content)
	}
	if !strings.Contains(res.Summary, "no AWS credentials") {
		t.Errorf("summary %q", res.Summary)
	}
}
