package tui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
	"github.com/SomnaiseResearch/terrafy/internal/selfupdate"
)

func TestCheckUpdate(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"tag_name":"v0.5.0","html_url":"https://example.test/v0.5.0"}`)
	}))
	defer srv.Close()
	oldAPI, oldVersion := selfupdate.APIBase, buildinfo.Version
	selfupdate.APIBase = srv.URL
	defer func() { selfupdate.APIBase, buildinfo.Version = oldAPI, oldVersion }()
	t.Setenv("TERRAFY_NO_UPDATE_CHECK", "")

	home := t.TempDir()
	buildinfo.Version = "0.4.0"
	msg, ok := checkUpdate(home)().(updateMsg)
	if !ok || msg.latest != "0.5.0" || msg.current != "0.4.0" {
		t.Fatalf("%#v", msg)
	}
	if _, err := os.Stat(filepath.Join(home, "cache", "update-check.json")); err != nil {
		t.Fatal(err)
	}
	// Within a day the cache answers.
	if _, ok := checkUpdate(home)().(updateMsg); !ok || hits.Load() != 1 {
		t.Errorf("hits %d", hits.Load())
	}
	if line := updateLine(msg); !strings.Contains(line, "terrafy 0.5.0 is out (this is 0.4.0): type") || !strings.Contains(line, "/update") || !strings.Contains(line, "terrafy update") {
		t.Errorf("%q", line)
	}
	// Nothing for the latest release, a build from source or when turned off.
	buildinfo.Version = "0.5.0"
	if m := checkUpdate(home)(); m != nil {
		t.Errorf("latest release: %#v", m)
	}
	buildinfo.Version = "dev"
	if m := checkUpdate(t.TempDir())(); m != nil {
		t.Errorf("dev build: %#v", m)
	}
	buildinfo.Version = "0.4.0"
	t.Setenv("TERRAFY_NO_UPDATE_CHECK", "1")
	if m := checkUpdate(t.TempDir())(); m != nil {
		t.Errorf("turned off: %#v", m)
	}
}

// TestSlashUpdateWithoutInstalling covers /update where nothing is to be
// installed; installing would replace the test binary itself.
func TestSlashUpdateWithoutInstalling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v0.5.0","html_url":"https://example.test/v0.5.0"}`)
	}))
	defer srv.Close()
	oldAPI, oldVersion := selfupdate.APIBase, buildinfo.Version
	selfupdate.APIBase = srv.URL
	defer func() { selfupdate.APIBase, buildinfo.Version = oldAPI, oldVersion }()
	for version, want := range map[string]string{
		"0.5.0":     "terrafy 0.5.0 is the latest release.",
		"0.6.0-dev": "This terrafy (0.6.0-dev) is newer than the latest release (0.5.0).",
	} {
		buildinfo.Version = version
		msg, ok := selfUpdate()().(updateDoneMsg)
		if !ok || !strings.Contains(msg.text, want) {
			t.Errorf("%s: %#v", version, msg)
		}
	}
}
