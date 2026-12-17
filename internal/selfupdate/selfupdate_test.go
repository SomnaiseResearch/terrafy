package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeBinary is a script that answers version --json like terrafy.
func fakeBinary(ver string) []byte {
	return []byte("#!/bin/sh\necho '{\"version\":\"" + ver + "\"}'\n")
}

func tarGz(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		data []byte
	}{{"README.md", []byte("readme")}, {name, content}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write(f.data)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// fakeGitHub serves a latest release v9.9.9 whose binary reports
// reported, with a checksums.txt that lists sum (the right one when
// empty).
func fakeGitHub(t *testing.T, reported, sum string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake binary is a shell script")
	}
	archive := tarGz(t, "terrafy", fakeBinary(reported))
	if sum == "" {
		s := sha256.Sum256(archive)
		sum = hex.EncodeToString(s[:])
	}
	name := AssetName("9.9.9", runtime.GOOS, runtime.GOARCH)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/" + Repo + "/releases/latest", "/repos/" + Repo + "/releases/tags/v9.9.9":
			fmt.Fprint(w, `{"tag_name":"v9.9.9","html_url":"https://example.test/v9.9.9","body":"### Added\n- A new tool\n- Another one\n"}`)
		case "/" + Repo + "/releases/download/v9.9.9/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n%s  terrafy_9.9.9_plan9_amd64.tar.gz\n", sum, name, strings.Repeat("0", 64))
		case "/" + Repo + "/releases/download/v9.9.9/" + name:
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	oldAPI, oldDL := APIBase, DownloadBase
	APIBase, DownloadBase = srv.URL, srv.URL
	t.Cleanup(func() { APIBase, DownloadBase = oldAPI, oldDL })
}

func oldBinary(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "terrafy")
	if err := os.WriteFile(exe, fakeBinary("1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestInstall(t *testing.T) {
	fakeGitHub(t, "9.9.9", "")
	r, err := Find(context.Background(), http.DefaultClient, "")
	if err != nil || r.Version() != "9.9.9" || !strings.Contains(r.Body, "A new tool") {
		t.Fatalf("%+v %v", r, err)
	}
	exe := oldBinary(t)
	var steps []string
	if err := Install(context.Background(), http.DefaultClient, r, exe, func(s string) { steps = append(steps, s) }); err != nil {
		t.Fatal(err)
	}
	if got, err := reportedVersion(context.Background(), exe); err != nil || got != "9.9.9" {
		t.Fatalf("installed binary reports %q %v", got, err)
	}
	if !strings.Contains(strings.Join(steps, "\n"), "Checked "+AssetName("9.9.9", runtime.GOOS, runtime.GOARCH)+" against checksums.txt") {
		t.Errorf("steps: %v", steps)
	}
	entries, _ := os.ReadDir(filepath.Dir(exe))
	if len(entries) != 1 {
		t.Errorf("leftovers next to the binary: %v", entries)
	}
}

func TestInstallChangesNothingOnAProblem(t *testing.T) {
	for _, c := range []struct {
		name, reported, sum, want string
	}{
		{"checksum", "9.9.9", strings.Repeat("ab", 32), "does not match checksums.txt"},
		{"version", "9.9.8", "", `reports version "9.9.8" instead of 9.9.9`},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakeGitHub(t, c.reported, c.sum)
			r, err := Find(context.Background(), http.DefaultClient, "v9.9.9")
			if err != nil {
				t.Fatal(err)
			}
			exe := oldBinary(t)
			err = Install(context.Background(), http.DefaultClient, r, exe, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "nothing was changed") {
				t.Fatalf("%v", err)
			}
			if got, _ := reportedVersion(context.Background(), exe); got != "1.0.0" {
				t.Errorf("the old binary was replaced: %s", got)
			}
			entries, _ := os.ReadDir(filepath.Dir(exe))
			if len(entries) != 1 {
				t.Errorf("leftovers: %v", entries)
			}
		})
	}
}

func TestInstallNeedsAWritableDirectory(t *testing.T) {
	fakeGitHub(t, "9.9.9", "")
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	r, _ := Find(context.Background(), http.DefaultClient, "")
	exe := oldBinary(t)
	dir := filepath.Dir(exe)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	if err := Install(context.Background(), http.DefaultClient, r, exe, nil); err == nil || !strings.Contains(err.Error(), "is not writable") {
		t.Fatalf("%v", err)
	}
}

func TestFindAMissingRelease(t *testing.T) {
	fakeGitHub(t, "9.9.9", "")
	if _, err := Find(context.Background(), http.DefaultClient, "v0.0.1"); err == nil || !strings.Contains(err.Error(), "there is no release v0.0.1") {
		t.Fatalf("%v", err)
	}
}

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		cur, rel string
		want     int
	}{
		{"0.4.0", "v0.5.0", 1},
		{"0.4.0", "v0.4.0", 0},
		{"0.5.0-dev", "v0.4.0", -1},
		{"0.5.0-dev", "v0.5.0", 1},
		{"dev", "v0.1.0", 1},
	} {
		if got, err := Compare(c.cur, c.rel); err != nil || got != c.want {
			t.Errorf("Compare(%s, %s) = %d %v, want %d", c.cur, c.rel, got, err, c.want)
		}
	}
}

func TestChecksumOfAndManaged(t *testing.T) {
	sums := "aaa  terrafy_1_linux_amd64.tar.gz\nBBB *terrafy_1_darwin_arm64.tar.gz\n"
	if checksumOf(sums, "terrafy_1_darwin_arm64.tar.gz") != "bbb" || checksumOf(sums, "terrafy_1_windows_amd64.zip") != "" {
		t.Error("checksumOf")
	}
	if Managed("/opt/homebrew/Cellar/terrafy/0.4.0/bin/terrafy") != "Homebrew" || Managed("/usr/local/bin/terrafy") != "" {
		t.Error("Managed")
	}
	if AssetName("0.4.0", "windows", "amd64") != "terrafy_0.4.0_windows_amd64.zip" {
		t.Error("AssetName")
	}
}
