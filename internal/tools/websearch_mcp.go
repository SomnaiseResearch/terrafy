package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
)

// Free search services that agents may use without a key, through MCP,
// at lower rate limits: Parallel ("free for agents via MCP") and Exa (a
// free rate limit without sign-in). Hermes Agent rotates through such free
// tiers in the same way when it has no key.
const (
	parallelSearchMCP = "https://search.parallel.ai/mcp"
	exaSearchMCP      = "https://mcp.exa.ai/mcp"
)

// searchParallel asks Parallel's free search MCP. It answers with JSON:
// results with url, title, publish_date and excerpts of the page.
func searchParallel(ctx context.Context, q string, n int) ([]SearchResult, error) {
	text, err := callSearchMCP(ctx, parallelSearchMCP, "web_search", map[string]any{
		"objective":      q,
		"search_queries": []string{q},
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Results []struct {
			URL         string   `json:"url"`
			Title       string   `json:"title"`
			PublishDate string   `json:"publish_date"`
			Excerpts    []string `json:"excerpts"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil, fmt.Errorf("unexpected answer: %.120s", text)
	}
	var results []SearchResult
	for _, r := range out.Results {
		if len(results) == n {
			break
		}
		snippet := strings.Join(r.Excerpts, " ")
		if r.PublishDate != "" {
			snippet = "(" + r.PublishDate + ") " + snippet
		}
		results = append(results, SearchResult{Title: r.Title, URL: r.URL, Snippet: snippet})
	}
	return results, nil
}

// searchExaFree asks Exa's free search MCP.
func searchExaFree(ctx context.Context, q string, n int) (string, error) {
	return callSearchMCP(ctx, exaSearchMCP, "web_search_exa", map[string]any{
		"query":      q,
		"numResults": n,
	})
}

// callSearchMCP connects to a search MCP server, calls one tool and
// returns its text.
func callSearchMCP(ctx context.Context, endpoint, tool string, args map[string]any) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: brand.Binary, Version: buildinfo.Version}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint:   endpoint,
		HTTPClient: &http.Client{Timeout: 45 * time.Second, Transport: userAgentTransport{http.DefaultTransport}},
	}
	sess, err := client.Connect(cctx, transport, nil)
	if err != nil {
		return "", err
	}
	defer sess.Close()
	res, err := sess.CallTool(cctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
			b.WriteString("\n")
		}
	}
	text := strings.TrimSpace(b.String())
	if res.IsError {
		if text == "" {
			text = "the search failed"
		}
		return "", errors.New(text)
	}
	if text == "" {
		return "", fmt.Errorf("%s returned nothing", tool)
	}
	return text, nil
}

// userAgentTransport names Terrafy in every request.
type userAgentTransport struct{ base http.RoundTripper }

func (u userAgentTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", UserAgent())
	return u.base.RoundTrip(r)
}
