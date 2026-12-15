package mcpserve

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tftools"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func connect(t *testing.T, o Options) (*mcp.ClientSession, string) {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join("..", "policy", "testdata", "insecure")
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, _ := os.ReadFile(filepath.Join(src, e.Name()))
		if err := os.WriteFile(filepath.Join(root, e.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := tftools.NewEngine(root, t.TempDir(), config.Defaults(), nil)
	env := &tools.Env{Root: root, WorkDir: root, Files: tools.NewFileTracker(), Checkpoints: tools.NewCheckpoints(), Todos: &tools.TodoList{}, OutputLimit: 200000}
	server := NewServer(Tools(e, env, o), env)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs, root
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range list.Tools {
		names = append(names, tl.Name)
	}
	return names
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// TestServerOffersChecksNeverApplies: another agent gets the checks and
// lookups, never applies, state changes, terraform test, the shell or file
// writes; the sandbox and cloud tools only when asked for.
func TestServerOffersChecksNeverApplies(t *testing.T) {
	cs, _ := connect(t, Options{})
	names := toolNames(t, cs)
	for _, want := range []string{"tf_check", "tf_schema", "tf_docs", "tf_plan", "tf_validate", "tf_map", "scan", "aws_iam_actions", "tf_upgrade"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s is not offered: %v", want, names)
		}
	}
	for _, never := range []string{"tf_apply", "tf_state", "tf_test", "tf_init", "bash", "write", "edit", "sandbox_apply", "cloud_context", "import_discover"} {
		if slices.Contains(names, never) {
			t.Errorf("%s is offered", never)
		}
	}
	more, _ := connect(t, Options{Sandbox: true, Cloud: true})
	names = toolNames(t, more)
	for _, want := range []string{"sandbox_apply", "cloud_context", "import_discover"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s is not offered when asked for: %v", want, names)
		}
	}
	if slices.Contains(names, "tf_apply") {
		t.Error("tf_apply is offered with --sandbox --cloud")
	}
}

// TestServerScansAndStaysInTheProject: a scan returns the policy findings
// of the project, and a call that reaches outside it is refused.
func TestServerScansAndStaysInTheProject(t *testing.T) {
	cs, _ := connect(t, Options{})
	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "scan", Arguments: map[string]any{"tools": []string{"policy"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || !strings.Contains(text(res), "TFY-AWS-") {
		t.Fatalf("scan: error %v, %.300s", res.IsError, text(res))
	}
	outside := t.TempDir()
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "scan", Arguments: map[string]any{"dir": outside, "tools": []string{"policy"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("a scan outside the project ran: %.300s", text(res))
	}
}

// TestStdioServer runs the built binary as an MCP server over standard
// input and output, as Claude Code or Cursor start it, and runs the quality
// gate on a small module. Set TERRAFY_MCP_IT to the path of a terrafy
// binary (needs terraform on the PATH).
func TestStdioServer(t *testing.T) {
	bin := os.Getenv("TERRAFY_MCP_IT")
	if bin == "" {
		t.Skip("TERRAFY_MCP_IT not set")
	}
	root := t.TempDir()
	module := `terraform {
  required_version = ">= 1.5"
}

variable "name" {
  type        = string
  description = "A name."
  default     = "demo"
}

resource "terraform_data" "this" {
  input = var.name
}

output "id" {
  description = "The id."
  value       = terraform_data.this.id
}
`
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(module), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "mcp", "serve", root)
	cmd.Env = append(os.Environ(), "TERRAFY_HOME="+t.TempDir())
	ctx := context.Background()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if init := cs.InitializeResult(); init == nil || !strings.Contains(init.Instructions, "tf_check") {
		t.Fatalf("no instructions: %+v", init)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "tf_check", Arguments: map[string]any{"dir": "."}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("tf_check: %.1500s", text(res))
	if res.IsError {
		t.Fatalf("tf_check failed")
	}
}
