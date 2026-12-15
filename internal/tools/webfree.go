package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
)

// The free ring: services that offer web search and page reading to agents
// without a key, through their MCP servers. They are asked in turn, so that
// no single free tier carries all the load, the way Hermes Agent rotates
// them; one that refuses or limits a request hands over to the next and
// rests for a while. A key, when there is one, always comes first.

// keenableMCP is Keenable's public MCP server; without a key it is rate
// limited but free.
const keenableMCP = "https://api.keenable.ai/mcp"

// freeRest is how long a free service is asked last after it refused or
// failed a request.
const freeRest = 3 * time.Minute

type freeService struct {
	name   string
	search func(ctx context.Context, q string, n int) (string, []SearchResult, error)
	fetch  func(ctx context.Context, u string) (string, error)
}

// freeRing is a variable so that tests can replace the services.
var freeRing = []freeService{
	{"parallel", func(ctx context.Context, q string, n int) (string, []SearchResult, error) {
		r, err := searchParallel(ctx, q, n)
		return "", r, err
	}, fetchParallel},
	{"exa-free", func(ctx context.Context, q string, n int) (string, []SearchResult, error) {
		text, err := searchExaFree(ctx, q, n)
		return text, nil, err
	}, fetchExaFree},
	{"keenable", searchKeenable, fetchKeenable},
}

var (
	ringTurn  atomic.Uint64
	restMu    sync.Mutex
	restUntil = map[string]time.Time{}
)

// freeOrder lists the free services starting at the next one in turn, the
// resting ones last. Only a real request takes a turn.
func freeOrder(takeTurn bool) []freeService {
	if len(freeRing) == 0 {
		return nil
	}
	turn := ringTurn.Load()
	if takeTurn {
		turn = ringTurn.Add(1) - 1
	}
	start := int(turn % uint64(len(freeRing)))
	var ready, resting []freeService
	restMu.Lock()
	now := time.Now()
	for i := range freeRing {
		s := freeRing[(start+i)%len(freeRing)]
		if now.Before(restUntil[s.name]) {
			resting = append(resting, s)
		} else {
			ready = append(ready, s)
		}
	}
	restMu.Unlock()
	return append(ready, resting...)
}

// restFree asks a free service last for a while after it refused, limited
// or failed a request.
func restFree(name string) {
	restMu.Lock()
	restUntil[name] = time.Now().Add(freeRest)
	restMu.Unlock()
}

func isFree(backend string) bool {
	for _, s := range freeRing {
		if s.name == backend {
			return true
		}
	}
	return false
}

// freeFetch reads a page through the free ring: for pages the local fetch
// could not read (blocked, rate limited, rendered by JavaScript).
func freeFetch(ctx context.Context, u string) (text, via string, err error) {
	var errs []string
	for _, s := range freeOrder(true) {
		t, ferr := s.fetch(ctx, u)
		if ferr != nil {
			restFree(s.name)
			errs = append(errs, s.name+": "+oneLineErr(ferr))
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if strings.TrimSpace(t) != "" {
			return t, s.name, nil
		}
		errs = append(errs, s.name+": empty")
	}
	return "", "", errors.New(strings.Join(errs, "; "))
}

// dropKeenableSession removes the session id Keenable puts on the first
// line; Terrafy does not send it back.
func dropKeenableSession(text string) string {
	if first, rest, ok := strings.Cut(text, "\n"); ok && strings.HasPrefix(first, "session_id:") {
		return strings.TrimSpace(rest)
	}
	return text
}

func searchKeenable(ctx context.Context, q string, n int) (string, []SearchResult, error) {
	text, err := callSearchMCP(ctx, keenableMCP, "search_web_pages", map[string]any{"query": q, "max_results": n})
	if err != nil {
		return "", nil, err
	}
	return dropKeenableSession(text), nil, nil
}

func fetchKeenable(ctx context.Context, u string) (string, error) {
	text, err := callSearchMCP(ctx, keenableMCP, "fetch_page_content", map[string]any{"url": u, "max_chars": 200000})
	if err != nil {
		return "", err
	}
	return dropKeenableSession(text), nil
}

func fetchExaFree(ctx context.Context, u string) (string, error) {
	return callSearchMCP(ctx, exaSearchMCP, "web_fetch_exa", map[string]any{"urls": []string{u}, "maxCharacters": 40000})
}

// fetchParallel reads a page through Parallel; it answers with JSON, the
// full page when asked for it, excerpts otherwise.
func fetchParallel(ctx context.Context, u string) (string, error) {
	text, err := callSearchMCP(ctx, parallelSearchMCP, "web_fetch", map[string]any{"urls": []string{u}, "full_content": true})
	if err != nil {
		return "", err
	}
	var out struct {
		Results []struct {
			Title       string   `json:"title"`
			FullContent string   `json:"full_content"`
			Excerpts    []string `json:"excerpts"`
		} `json:"results"`
	}
	if json.Unmarshal([]byte(text), &out) != nil || len(out.Results) == 0 {
		return "", fmt.Errorf("unexpected answer: %.120s", text)
	}
	r := out.Results[0]
	body := r.FullContent
	if strings.TrimSpace(body) == "" {
		body = strings.Join(r.Excerpts, "\n\n")
	}
	if r.Title != "" {
		body = "# " + r.Title + "\n\n" + body
	}
	return body, nil
}

// The search cache keeps answers for a while and merges identical
// searches that run at the same time (sub-agents often search alike).
const searchTTL = 20 * time.Minute

type searchCall struct {
	done chan struct{}
	res  *Result
}

var (
	searchMu       sync.Mutex
	searchCache    = map[string]searchCacheEntry{}
	searchInflight = map[string]*searchCall{}
)

type searchCacheEntry struct {
	res *Result
	at  time.Time
}

func searchKey(q string, n int) string {
	return strings.Join(strings.Fields(strings.ToLower(q)), " ") + "|" + fmt.Sprint(n)
}

// cachedSearch runs search once per key: a cached answer, the answer of
// an identical search that is still running, or a new one. Only answers
// that are not errors are kept.
func cachedSearch(ctx context.Context, key string, search func() *Result) *Result {
	searchMu.Lock()
	if e, ok := searchCache[key]; ok && time.Since(e.at) < searchTTL {
		searchMu.Unlock()
		c := *e.res
		c.Summary += " (cached)"
		return &c
	}
	if call, ok := searchInflight[key]; ok {
		searchMu.Unlock()
		select {
		case <-call.done:
			c := *call.res
			return &c
		case <-ctx.Done():
			return Errorf("search cancelled")
		}
	}
	call := &searchCall{done: make(chan struct{})}
	searchInflight[key] = call
	searchMu.Unlock()

	res := search()
	searchMu.Lock()
	delete(searchInflight, key)
	if !res.IsError {
		searchCache[key] = searchCacheEntry{res: res, at: time.Now()}
	}
	searchMu.Unlock()
	call.res = res
	close(call.done)
	c := *res
	return &c
}

// revealText makes hidden characters in free-service answers visible.
func revealText(s string) string {
	shown, _ := textsafe.Reveal(s)
	return shown
}
