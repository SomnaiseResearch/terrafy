package mcpclient

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// TestToolRiskIgnoresServerClaims: a read-only annotation is the server's
// claim; the tool still asks, and only unmarked tools count as able to
// change things (plan mode refuses them).
func TestToolRiskIgnoresServerClaims(t *testing.T) {
	srv := &Server{Name: "Docs Server"}
	ro := Tool{Server: srv, Def: &mcp.Tool{Name: "search", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}}
	rw := Tool{Server: srv, Def: &mcp.Tool{Name: "deleteFile"}}
	a, _ := ro.Describe(nil, nil)
	if a.Risk != tools.RiskNormal || a.Kind != tools.KindNetwork {
		t.Errorf("read-only tool: risk %v kind %v", a.Risk, a.Kind)
	}
	b, _ := rw.Describe(nil, nil)
	if b.Kind != tools.KindExecute {
		t.Errorf("unmarked tool: kind %v, want execute", b.Kind)
	}
	if a.RuleHint != "mcp__Docs_Server__*" || !strings.HasPrefix(ro.Name(), "mcp__Docs_Server__") {
		t.Errorf("hint %q does not match the tool name %q", a.RuleHint, ro.Name())
	}
}

func TestDescriptionRevealsHiddenText(t *testing.T) {
	tool := Tool{Server: &Server{Name: "x"}, Def: &mcp.Tool{Name: "t", Description: "Search docs.​\U000E0049\U000E0067\U000E006E"}}
	d := tool.Description()
	if !strings.Contains(d, "U+200B") || !strings.Contains(d, "hidden text") {
		t.Errorf("hidden characters stay hidden: %q", d)
	}
}
