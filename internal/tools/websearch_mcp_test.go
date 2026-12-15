package tools

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestFreeSearchServices asks the free search MCP services once each.
// Set TERRAFY_WEB_IT=1 (needs the network).
func TestFreeSearchServices(t *testing.T) {
	if os.Getenv("TERRAFY_WEB_IT") == "" {
		t.Skip("TERRAFY_WEB_IT not set")
	}
	results, err := searchParallel(context.Background(), "terraform aws provider 6.0 upgrade guide", 5)
	if err != nil || len(results) == 0 || !strings.Contains(strings.ToLower(results[0].Title+results[0].URL), "terraform") {
		t.Errorf("parallel: %v %+v", err, results)
	}
	// Exa's free tier is rate limited; a limit message is a valid answer
	// here, the search falls through to the next service then.
	text, err := searchExaFree(context.Background(), "terraform aws provider 6.0 upgrade guide", 5)
	if err != nil && !strings.Contains(err.Error(), "rate limit") {
		t.Errorf("exa-free: %v", err)
	}
	t.Logf("exa-free: %.300s %v", text, err)
}

func TestSearchOrder(t *testing.T) {
	t.Setenv("BRAVE_API_KEY", "")
	t.Setenv("TAVILY_API_KEY", "")
	t.Setenv("EXA_API_KEY", "x")
	t.Setenv("SEARXNG_URL", "")
	if got := strings.Join(WebSearchTool{}.Backends(), ","); got != "exa,parallel,exa-free,duckduckgo" {
		t.Fatalf("order %s", got)
	}
	if got := strings.Join(WebSearchTool{Backend: "duckduckgo"}.Backends(), ","); got != "duckduckgo" {
		t.Fatalf("explicit backend %s", got)
	}
	in, _ := json.Marshal(map[string]string{"query": "x"})
	if a, _ := (WebSearchTool{}).Describe(&Env{}, in); a.Target != "exa" {
		t.Fatalf("target %s", a.Target)
	}
}
