package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
	"github.com/SomnaiseResearch/terrafy/internal/selfupdate"
)

func runUpdate(t *testing.T, latest string, args ...string) (string, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/"+selfupdate.Repo+"/releases/latest" {
			fmt.Fprintf(w, `{"tag_name":%q,"html_url":"https://example.test/notes"}`, latest)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	old := selfupdate.APIBase
	selfupdate.APIBase = srv.URL
	defer func() { selfupdate.APIBase = old }()
	cmd := newUpdateCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

func TestUpdateCheck(t *testing.T) {
	old := buildinfo.Version
	defer func() { buildinfo.Version = old }()

	buildinfo.Version = "0.4.0"
	out, err := runUpdate(t, "v0.5.0", "--check")
	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 || !strings.Contains(out, "terrafy 0.5.0 is available (this is 0.4.0): run terrafy update.") || !strings.Contains(out, "Release notes: https://example.test/notes") {
		t.Fatalf("%q %v", out, err)
	}
	if out, err := runUpdate(t, "v0.4.0", "--check"); err != nil || !strings.Contains(out, "terrafy 0.4.0 is the latest release.") {
		t.Fatalf("%q %v", out, err)
	}
	buildinfo.Version = "0.5.0-dev"
	if out, err := runUpdate(t, "v0.4.0"); err != nil || !strings.Contains(out, "This terrafy (0.5.0-dev) is newer than the latest release (0.4.0).") {
		t.Fatalf("%q %v", out, err)
	}
}
