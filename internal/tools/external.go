package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terra/internal/runner"
)

// These fixed commands never accept model-supplied flags or a profile path.
func Cloud(ctx context.Context, provider string) (string, error) {
	var cmd []string
	switch provider {
	case "aws":
		cmd = []string{"aws", "sts", "get-caller-identity", "--query", "{account:Account,identity:Arn}", "--output", "json", "--no-cli-pager"}
	case "azure":
		cmd = []string{"az", "account", "show", "--query", "{subscription:id,tenant:tenantId,cloud:environmentName}", "--output", "json", "--only-show-errors"}
	case "gcp":
		cmd = []string{"gcloud", "config", "list", "--format=json(core.project,compute.region,compute.zone)", "--quiet"}
	default:
		return "", errors.New("expected aws, azure or gcp")
	}
	dir, err := os.MkdirTemp("", "terra-cloud-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	b, err := runner.Run(ctx, dir, []string{"AWS_PAGER=", "AWS_CLI_AUTO_PROMPT=off", "CLOUDSDK_CORE_DISABLE_PROMPTS=1"}, 8192, cmd[0], cmd[1:]...)
	if err != nil {
		return "", fmt.Errorf("check the installed %s CLI and your active login: %w", cmd[0], err)
	}
	var raw map[string]any
	if json.Unmarshal(b, &raw) != nil {
		return "", errors.New("unexpected cloud CLI response")
	}
	fields := map[string]string{}
	for _, k := range []string{"account", "identity", "subscription", "tenant", "cloud"} {
		if v, ok := raw[k].(string); ok {
			fields[k] = v
		}
	}
	for _, part := range []string{"core", "compute"} {
		attrs, _ := raw[part].(map[string]any)
		for _, k := range []string{"project", "region", "zone"} {
			if v, ok := attrs[k].(string); ok {
				fields[k] = v
			}
		}
	}
	if len(fields) == 0 {
		return "", errors.New("no active cloud context found")
	}
	data, _ := json.Marshal(fields)
	return provider + " CLI defaults (provider overrides may differ): " + string(data), nil
}

func Search(ctx context.Context, query string) (string, error) {
	key := os.Getenv("BRAVE_API_KEY")
	if key == "" {
		return "", errors.New("web search needs BRAVE_API_KEY")
	}
	if len(query) > 400 || strings.TrimSpace(query) == "" {
		return "", errors.New("supply a query of 1–400 bytes")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.search.brave.com/res/v1/web/search?count=5&q="+url.QueryEscape(query), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", key)
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("Brave search HTTP %d", res.StatusCode)
	}
	var page struct {
		Web struct {
			Results []struct{ Title, URL, Description string }
		}
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&page); err != nil {
		return "", err
	}
	var out strings.Builder
	for _, item := range page.Web.Results {
		fmt.Fprintf(&out, "%s\n%s\n%s\n\n", item.Title, item.URL, item.Description)
	}
	if out.Len() == 0 {
		return "No results.", nil
	}
	return out.String(), nil
}
