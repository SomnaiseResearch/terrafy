package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A DuckDuckGo refusal (HTTP 202) is reported as such, not as "no
// results", and further searches return at once until the pause ends.
func TestDuckDuckGoRefusalPausesSearch(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("<html>challenge</html>"))
	}))
	defer srv.Close()
	oldURL := ddgURL
	ddgURL = srv.URL
	ddgMu.Lock()
	ddgFailed, ddgLast = time.Time{}, time.Time{}
	ddgMu.Unlock()
	defer func() {
		ddgURL = oldURL
		ddgMu.Lock()
		ddgFailed = time.Time{}
		ddgMu.Unlock()
	}()
	tool := WebSearchTool{Backend: "duckduckgo"}
	run := func() *Result {
		in, _ := json.Marshal(map[string]any{"query": "terraform aws provider"})
		return tool.Run(context.Background(), &Env{}, in)
	}
	r := run()
	if !r.IsError || !strings.Contains(r.Content, "refused the automated query") || !strings.Contains(r.Content, "tf_docs") {
		t.Fatalf("first search: %+v", r)
	}
	start := time.Now()
	r = run()
	if !r.IsError || !strings.Contains(r.Content, "paused") || time.Since(start) > time.Second {
		t.Fatalf("second search: %+v (took %s)", r, time.Since(start))
	}
	if calls != 1 {
		t.Errorf("DuckDuckGo was asked %d times during the pause", calls)
	}
}
