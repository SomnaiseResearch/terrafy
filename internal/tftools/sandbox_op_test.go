package tftools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestSandboxToolRefusesUnknownOperation: /sandbox restart and a model
// that names an unknown operation get an error with the valid ones, not
// the status of the emulators.
func TestSandboxToolRefusesUnknownOperation(t *testing.T) {
	tool := SandboxTool{E: &Engine{Cfg: config.Defaults()}}
	input, _ := json.Marshal(map[string]string{"op": "restart"})
	res := tool.Run(context.Background(), &tools.Env{Root: t.TempDir()}, input)
	if !res.IsError || res.Content != `unknown operation "restart": use status, start or stop` {
		t.Fatalf("got %+v", res)
	}
}
