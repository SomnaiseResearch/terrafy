package tf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/SomnaiseResearch/terra/internal/project"
)

var (
	publicName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	slugName   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	release    = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$`)
)

func Docs(ctx context.Context, p *project.Project, provider, kind, name, version string) (string, error) {
	short, ok := strings.CutPrefix(provider, "hashicorp/")
	if !ok || !publicName.MatchString(short) || !strings.HasPrefix(name, short+"_") || !slugName.MatchString(name) {
		return "", errors.New("use a public hashicorp/<provider> and a matching full type name")
	}
	folder, legacy := "resources", "r"
	switch kind {
	case "resource":
	case "data":
		folder, legacy = "data-sources", "d"
	default:
		return "", errors.New("expected resource or data")
	}
	locks, err := Locks(p)
	if err != nil {
		return "", err
	}
	if version == "" {
		version = locks[provider]
	}
	if !release.MatchString(version) {
		return "", errors.New("no exact release in lock file, supply an explicit version like 3.7.2")
	}
	if locked := locks[provider]; locked != "" && locked != version {
		return "", fmt.Errorf("version differs from project lock (%s)", locked)
	}
	slug := strings.TrimPrefix(name, short+"_")
	base := fmt.Sprintf("https://raw.githubusercontent.com/hashicorp/terraform-provider-%s/v%s/", short, version)
	old := "website/docs/" + legacy + "/" + slug + ".html."
	client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, suffix := range []string{"docs/" + folder + "/" + slug + ".md", old + "markdown", old + "md"} {
		req, err := http.NewRequestWithContext(ctx, "GET", base+suffix, nil)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		if err != nil {
			return "", err
		}
		if resp.StatusCode == 404 {
			continue
		}
		if resp.StatusCode != 200 {
			return "", fmt.Errorf("documentation returned HTTP %d", resp.StatusCode)
		}
		return base + suffix + "\n" + string(data), nil
	}
	return "", fmt.Errorf("no matching documentation for %s %s at v%s", provider, name, version)
}
