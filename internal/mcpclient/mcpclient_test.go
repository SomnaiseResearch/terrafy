package mcpclient

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func TestToolName(t *testing.T) {
	if got := ToolName("terraform registry", "search.docs"); got != "mcp__terraform_registry__search_docs" {
		t.Fatalf("got %s", got)
	}
}

// TestHashiCorpServer connects to hashicorp/terraform-mcp-server in Docker.
// Set TERRAFY_MCP_IT=1 to run it.
func TestHashiCorpServer(t *testing.T) {
	if os.Getenv("TERRAFY_MCP_IT") == "" {
		t.Skip("TERRAFY_MCP_IT not set")
	}
	m := Connect(context.Background(), map[string]config.MCPServer{
		"terraform": {Command: "docker", Args: []string{"run", "-i", "--rm", "hashicorp/terraform-mcp-server"}},
	})
	defer m.Close()
	s := m.Servers[0]
	if s.Err != nil {
		t.Fatal(s.Err)
	}
	var names []string
	var latest *Tool
	for _, def := range s.Tools {
		names = append(names, def.Name)
		if def.Name == "get_latest_provider_version" {
			tl := Tool{Server: s, Def: def}
			latest = &tl
		}
	}
	t.Logf("%d tools: %v", len(names), names)
	if latest == nil {
		t.Skip("get_latest_provider_version not offered")
	}
	t.Logf("schema: %s", latest.Schema())
	in, _ := json.Marshal(map[string]string{"namespace": "hashicorp", "name": "aws"})
	res := latest.Run(context.Background(), &tools.Env{OutputLimit: 4000}, in)
	t.Logf("result (error=%v): %s", res.IsError, res.Content)
}
