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
	return t.Fg(t.Warning).Render("▏") + " " + brand.Binary + " " + msg.latest + " is out (this is " + msg.current + "): type " +
		t.Code.Render("/update") + ", or quit and run " + t.Code.Render(brand.Binary+" update")
}

// updateDoneMsg carries what /update did.
type updateDoneMsg struct{ text string }

// selfUpdate installs the latest release in place of the running binary,
// as terrafy update does; the running program keeps its version until it
// starts again.
func selfUpdate() tea.Cmd {
	return func() tea.Msg {
		t := ui.Current()
		fail := func(err error) tea.Msg {
			return updateDoneMsg{t.Fg(t.Error).Render("  Update failed: " + err.Error())}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		client := &http.Client{Timeout: 3 * time.Minute}
		cur := buildinfo.Get().Version
		r, err := selfupdate.Find(ctx, client, "")
		if err != nil {
			return fail(err)
		}
		switch n, _ := selfupdate.Compare(cur, r.Tag); {
		case n == 0:
			return updateDoneMsg{"  " + brand.Binary + " " + cur + " is the latest release."}
		case n < 0:
			return updateDoneMsg{"  This " + brand.Binary + " (" + cur + ") is newer than the latest release (" + r.Version() + ")."}
		}
		exe, err := selfupdate.Executable()
		if err != nil {
			return fail(err)
		}
		if pm := selfupdate.Managed(exe); pm != "" {
			return updateDoneMsg{"  " + pm + " manages " + exe + ": update " + brand.Binary + " with " + pm + "'s own upgrade command."}
		}
		if err := selfupdate.Install(ctx, client, r, exe, nil); err != nil {
			return fail(err)
		}
		text := "  Installed " + brand.Binary + " " + r.Version() + " (checked against the release's checksums). Quit and start " +
			brand.Binary + " again to use it."
		if r.URL != "" {
			text += "\n  " + t.Faint.Render("What changed: "+r.URL)
		}
		return updateDoneMsg{text}
	}
}
