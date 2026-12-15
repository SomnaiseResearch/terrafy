package tools

import (
	"context"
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
	if text, _, err := searchKeenable(context.Background(), "terraform aws provider 6.0 upgrade guide", 5); err != nil || strings.HasPrefix(text, "session_id") {
		t.Errorf("keenable: %v %.200s", err, text)
	}
	for _, s := range freeRing {
		text, err := s.fetch(context.Background(), "https://example.com/")
		if err != nil && !strings.Contains(err.Error(), "rate limit") {
			t.Errorf("%s fetch: %v", s.name, err)
		} else if err == nil && !strings.Contains(text, "Example Domain") && !strings.Contains(text, "documentation examples") {
			t.Errorf("%s fetch: %.200s", s.name, text)
		}
	}
}
