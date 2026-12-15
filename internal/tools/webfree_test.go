package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// withRing replaces the free services and clears the turn, the rests and
// the search cache for one test.
func withRing(t *testing.T, ring []freeService) {
	reset := func() {
		ringTurn.Store(0)
		restMu.Lock()
		restUntil = map[string]time.Time{}
		restMu.Unlock()
		searchMu.Lock()
		searchCache = map[string]searchCacheEntry{}
		searchMu.Unlock()
	}
	old := freeRing
	freeRing = ring
	reset()
	t.Cleanup(func() { freeRing = old; reset() })
	for _, k := range keyedServices {
		t.Setenv(k.env, "")
	}
	t.Setenv("SEARXNG_URL", "")
}

type recorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *recorder) add(s string) {
	r.mu.Lock()
	r.calls = append(r.calls, s)
	r.mu.Unlock()
}

func fakeFree(name string, fail bool, rec *recorder) freeService {
	return freeService{name: name,
		search: func(ctx context.Context, q string, n int) (string, []SearchResult, error) {
			rec.add(name)
			if fail {
				return "", nil, errors.New("429 rate limited")
			}
			return "", []SearchResult{{Title: name + " result", URL: "https://example.com/" + name}}, nil
		},
		fetch: func(ctx context.Context, u string) (string, error) {
			rec.add("fetch " + name)
			if fail {
				return "", errors.New("HTTP 403")
			}
			return "# Page from " + name + "\n\ncontent", nil
		}}
}

// TestSearchOrder: services with a key first (a key saved in Terrafy
// counts like one in the environment), SearXNG, the free ring, DuckDuckGo
// last; a chosen service with a key is rescued by the free ring; listing
// the order takes no turn.
func TestSearchOrder(t *testing.T) {
	withRing(t, []freeService{{name: "parallel"}, {name: "exa-free"}, {name: "keenable"}})
	t.Setenv("EXA_API_KEY", "x")
	if got := strings.Join(WebSearchTool{}.Backends(), ","); got != "exa,parallel,exa-free,keenable,duckduckgo" {
		t.Fatalf("order %s", got)
	}
	in, _ := json.Marshal(map[string]string{"query": "x"})
	if a, _ := (WebSearchTool{}).Describe(&Env{}, in); a.Target != "exa" {
		t.Fatalf("target %s", a.Target)
	}
	t.Setenv("EXA_API_KEY", "")
	if got := (WebSearchTool{Keys: map[string]string{"brave": "k"}}).Backends(); got[0] != "brave" {
		t.Fatalf("a saved key is not used: %v", got)
	}
	if got := strings.Join(WebSearchTool{Keys: map[string]string{"brave": "k"}, NoFree: true}.Backends(), ","); got != "brave" {
		t.Fatalf("without the free services: %s", got)
	}
	if got := (WebSearchTool{Backend: "tavily"}).Backends(); got[0] != "tavily" || len(got) != 4 {
		t.Fatalf("a chosen keyed service has no rescue: %v", got)
	}
	if got := strings.Join(WebSearchTool{Backend: "duckduckgo"}.Backends(), ","); got != "duckduckgo" {
		t.Fatalf("explicit backend %s", got)
	}
	if ringTurn.Load() != 0 {
		t.Fatal("listing the order took a turn of the ring")
	}
}

// TestFreeRingTakesTurnsAndRests: searches start at the next free service
// in turn; one that refuses hands over to the next and is asked last for a
// while.
func TestFreeRingTakesTurnsAndRests(t *testing.T) {
	rec := &recorder{}
	withRing(t, []freeService{fakeFree("parallel", false, rec), fakeFree("exa-free", true, rec), fakeFree("keenable", false, rec)})
	search := func(q string) *Result {
		in, _ := json.Marshal(map[string]string{"query": q})
		return WebSearchTool{}.Run(context.Background(), &Env{}, in)
	}
	want := []string{"parallel", "keenable", "keenable", "parallel"}
	for i, q := range []string{"one", "two", "three", "four"} {
		if r := search(q); r.IsError || !strings.Contains(r.Summary, want[i]) {
			t.Fatalf("search %q: %s %s", q, r.Summary, r.Content)
		}
	}
	if got := strings.Join(rec.calls, ","); got != "parallel,exa-free,keenable,keenable,parallel" {
		t.Fatalf("calls %s", got)
	}
	if order := (WebSearchTool{NoFree: false}).Backends(); order[len(order)-2] != "exa-free" {
		t.Fatalf("the refusing service is not asked last: %v", order)
	}
}

// TestSearchCacheMergesIdenticalSearches: identical searches at the same
// time run once, a later one comes from the cache (case and spaces do not
// matter), and failures are not kept.
func TestSearchCacheMergesIdenticalSearches(t *testing.T) {
	withRing(t, nil)
	var runs atomic.Int32
	release := make(chan struct{})
	slow := func() *Result { runs.Add(1); <-release; return &Result{Content: "hits", Summary: "results via fake"} }
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := cachedSearch(context.Background(), searchKey("Same  Query", 8), slow); r.Content != "hits" {
				t.Errorf("merged search got %q", r.Content)
			}
		}()
	}
	for runs.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if runs.Load() != 1 {
		t.Fatalf("%d searches ran for one query", runs.Load())
	}
	if r := cachedSearch(context.Background(), searchKey("same query", 8), slow); !strings.Contains(r.Summary, "cached") || runs.Load() != 1 {
		t.Fatalf("not from the cache: %s", r.Summary)
	}
	fails := func() *Result { runs.Add(1); return Errorf("down") }
	cachedSearch(context.Background(), searchKey("other", 8), fails)
	cachedSearch(context.Background(), searchKey("other", 8), fails)
	if runs.Load() != 3 {
		t.Fatalf("a failure was cached: %d runs", runs.Load())
	}
}

// TestFetchRescue: the free ring reads a page the local fetch could not,
// skipping a refusing service; a missing page is not rescued; a private
// address never goes to a free service.
func TestFetchRescue(t *testing.T) {
	rec := &recorder{}
	withRing(t, []freeService{fakeFree("parallel", true, rec), fakeFree("exa-free", false, rec)})
	text, via, err := freeFetch(context.Background(), "https://blocked.example/page")
	if err != nil || via != "exa-free" || !strings.Contains(text, "Page from exa-free") {
		t.Fatalf("rescue: %v %s %q", err, via, text)
	}
	for _, c := range []struct {
		text string
		err  error
		want bool
	}{
		{"", errors.New("HTTP 403 from https://x"), true},
		{"", errors.New("HTTP 404 from https://x"), false},
		{"<div id=app></div>", nil, true},
		{strings.Repeat("Terraform documentation text. ", 20), nil, false},
	} {
		if got := rescuable(c.text, c.err); got != c.want {
			t.Errorf("rescuable(%.30q, %v) = %v", c.text, c.err, got)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	rec.calls = nil
	in, _ := json.Marshal(map[string]string{"url": srv.URL + "/private"})
	if res := (WebFetchTool{}).Run(context.Background(), &Env{}, in); !res.IsError || len(rec.calls) != 0 {
		t.Fatalf("a private address went to a free service: %v %v", res.IsError, rec.calls)
	}
}
