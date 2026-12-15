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

func TestDuckDuckGoParsesSnippetsAndChallenge(t *testing.T) {
	page := `<html><body>
<div class="result results_links results_links_deep web-result ">
  <div class="links_main links_deep result__body">
    <h2 class="result__title">
      <a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fregistry.terraform.io%2Fproviders">Terraform <b>Registry</b></a>
    </h2>
    <a class="result__snippet" href="//duckduckgo.com/l/?uddg=x">Discover <b>providers</b> &amp; modules</a>
  </div>
</div>
</body></html>`
	challenge := `<html><body><div class="anomaly-modal">Unfortunately, bots use DuckDuckGo too.</div></body></html>`
	body := page
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	oldURL := ddgURL
	ddgURL = srv.URL
	defer func() { ddgURL = oldURL }()
	rs, err := queryDuckDuckGo(context.Background(), "terraform registry", 5)
	if err != nil || len(rs) != 1 || rs[0].URL != "https://registry.terraform.io/providers" || rs[0].Snippet != "Discover providers & modules" {
		t.Fatalf("results %+v err %v", rs, err)
	}
	body = challenge
	if _, err := queryDuckDuckGo(context.Background(), "terraform", 5); err == nil || !strings.Contains(err.Error(), "challenge") {
		t.Errorf("challenge page: %v", err)
	}
}

func TestPrivateHosts(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "127.0.0.1": true, "::1": true, "[::1]": true, "::ffff:127.0.0.1": true,
		"10.1.2.3": true, "172.20.0.1": true, "192.168.1.1": true, "169.254.169.254": true, "fe80::1": true,
		"registry.terraform.io": false, "8.8.8.8": false, "2606:4700::1111": false,
	} {
		if got := isPrivateHost(host); got != want {
			t.Errorf("%s: %v, want %v", host, got, want)
		}
	}
}
