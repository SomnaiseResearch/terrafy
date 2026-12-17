package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
	"github.com/SomnaiseResearch/terrafy/internal/selfupdate"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

// updateMsg says a newer release exists.
type updateMsg struct{ current, latest, url string }

// updateCheckEvery is how often the interface asks GitHub.
const updateCheckEvery = 24 * time.Hour

type updateCache struct {
	Checked time.Time `json:"checked"`
	Latest  string    `json:"latest"`
	URL     string    `json:"url"`
}

// checkUpdate looks for a newer release in the background, with GitHub
// asked at most once a day. Builds from source and TERRAFY_NO_UPDATE_CHECK
// skip it; a failure says nothing.
func checkUpdate(home string) tea.Cmd {
	return func() tea.Msg {
		cur := buildinfo.Get().Version
		if os.Getenv(brand.EnvVar("NO_UPDATE_CHECK")) != "" || cur == "dev" || strings.Contains(cur, "-dev") {
			return nil
		}
		path := filepath.Join(home, "cache", "update-check.json")
		var c updateCache
		if data, err := os.ReadFile(path); err != nil || json.Unmarshal(data, &c) != nil || time.Since(c.Checked) > updateCheckEvery {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r, err := selfupdate.Find(ctx, &http.Client{Timeout: 5 * time.Second}, "")
			if err != nil {
				return nil
			}
			c = updateCache{Checked: time.Now(), Latest: r.Version(), URL: r.URL}
			if data, err := json.Marshal(c); err == nil && os.MkdirAll(filepath.Dir(path), 0o700) == nil {
				_ = os.WriteFile(path, data, 0o600)
			}
		}
		if n, err := selfupdate.Compare(cur, c.Latest); err == nil && n > 0 {
			return updateMsg{current: cur, latest: c.Latest, url: c.URL}
		}
		return nil
	}
}

// updateLine is the notice for a newer release.
func updateLine(msg updateMsg) string {
	t := ui.Current()
	return t.Fg(t.Warning).Render("▏") + " " + brand.Binary + " " + msg.latest + " is out (this is " + msg.current + "): quit and run " +
		t.Code.Render(brand.Binary+" update")
}
