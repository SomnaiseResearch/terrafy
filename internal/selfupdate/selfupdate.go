// Package selfupdate replaces the running terrafy binary with a release
// from GitHub: it finds the release, downloads the archive for this
// platform, checks it against the release's checksums.txt, makes sure
// the new binary runs and reports the expected version, and only then
// swaps it in, in one rename.
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	version "github.com/hashicorp/go-version"
)

// Repo is the GitHub repository of the releases.
const Repo = "SomnaiseResearch/terrafy"

// The endpoints; tests point them at a local server.
var (
	APIBase      = "https://api.github.com"
	DownloadBase = "https://github.com"
)

// Limits of what a download may be.
const (
	maxArchive   = 256 << 20
	maxChecksums = 1 << 20
	maxBinary    = 512 << 20
)

// Release is a GitHub release.
type Release struct {
	Tag  string `json:"tag_name"`
	Body string `json:"body"`
	URL  string `json:"html_url"`
}

// Version is the release's version without the v.
func (r *Release) Version() string { return strings.TrimPrefix(r.Tag, "v") }

// Find returns the latest release, or the one with a tag (v0.4.0 or
// 0.4.0).
func Find(ctx context.Context, client *http.Client, tag string) (*Release, error) {
	url := APIBase + "/repos/" + Repo + "/releases/latest"
	if tag != "" {
		if !strings.HasPrefix(tag, "v") {
			tag = "v" + tag
		}
		url = APIBase + "/repos/" + Repo + "/releases/tags/" + tag
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach GitHub: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound && tag != "":
		return nil, fmt.Errorf("there is no release %s", tag)
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("GitHub refused the request (HTTP %d, the API allows 60 requests an hour without a token); try again later", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	var r Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return nil, fmt.Errorf("release data: %w", err)
	}
	if _, err := version.NewVersion(r.Version()); err != nil {
		return nil, fmt.Errorf("%q is not a release version", r.Tag)
	}
	return &r, nil
}

// Compare says how a release relates to the running version: -1 when the
// release is older, 0 the same, 1 newer. A build from source (dev) has
// no version to compare and counts as older than any release.
func Compare(current, release string) (int, error) {
	r, err := version.NewVersion(strings.TrimPrefix(release, "v"))
	if err != nil {
		return 0, err
	}
	c, err := version.NewVersion(strings.TrimPrefix(current, "v"))
	if err != nil {
		return 1, nil
	}
	return r.Compare(c), nil
}

// AssetName is the archive of a version for a platform.
func AssetName(ver, goos, goarch string) string {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return fmt.Sprintf("terrafy_%s_%s_%s%s", ver, goos, goarch, ext)
}

// Executable is the path of the running binary, links followed.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// Managed says which package manager owns a binary, if one does: its
// own upgrade command must replace it.
func Managed(exe string) string {
	p := filepath.ToSlash(exe)
	switch {
	case strings.Contains(p, "/Cellar/") || strings.Contains(p, "/homebrew/"):
		return "Homebrew"
	case strings.Contains(p, "/nix/store/"):
		return "Nix"
	case strings.Contains(p, "/scoop/"):
		return "Scoop"
	}
	return ""
}

// Install downloads a release for this platform and puts it in place of
// exe. progress, when set, hears each step.
func Install(ctx context.Context, client *http.Client, r *Release, exe string, progress func(string)) error {
	say := func(format string, args ...any) {
		if progress != nil {
			progress(fmt.Sprintf(format, args...))
		}
	}
	name := AssetName(r.Version(), runtime.GOOS, runtime.GOARCH)
	base := DownloadBase + "/" + Repo + "/releases/download/" + r.Tag
	dir := filepath.Dir(exe)
	// Fail early, before downloading, when the binary's directory cannot
	// take the new file.
	probe, err := os.CreateTemp(dir, ".terrafy-update-*")
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("%s is not writable: run terrafy update with the rights to change it (sudo on macOS and Linux), or reinstall terrafy into a directory of yours", dir)
		}
		return err
	}
	tmp := probe.Name()
	probe.Close()
	defer os.Remove(tmp)

	say("Downloading %s", name)
	sums, err := fetch(ctx, client, base+"/checksums.txt", maxChecksums)
	if err != nil {
		return fmt.Errorf("checksums.txt of %s: %w", r.Tag, err)
	}
	want := checksumOf(string(sums), name)
	if want == "" {
		return fmt.Errorf("%s has no build for %s/%s (%s is not in checksums.txt)", r.Tag, runtime.GOOS, runtime.GOARCH, name)
	}
	archive, err := fetch(ctx, client, base+"/"+name, maxArchive)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	sum := sha256.Sum256(archive)
	if got := hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("the checksum of %s does not match checksums.txt; nothing was changed", name)
	}
	say("Checked %s against checksums.txt", name)

	bin, err := extract(archive, runtime.GOOS)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if err := os.WriteFile(tmp, bin, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	// The new binary must run here and be the version it claims to be.
	if got, err := reportedVersion(ctx, tmp); err != nil {
		return fmt.Errorf("the new binary does not run here: %v; nothing was changed", err)
	} else if got != r.Version() {
		return fmt.Errorf("the new binary reports version %q instead of %s; nothing was changed", got, r.Version())
	}
	return replace(tmp, exe)
}

// fetch downloads a URL with a size limit.
func fetch(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("larger than %d MiB", limit>>20)
	}
	return data, nil
}

// checksumOf finds a file's SHA-256 in a checksums.txt.
func checksumOf(sums, name string) string {
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0])
		}
	}
	return ""
}

// extract reads the terrafy binary out of a release archive.
func extract(archive []byte, goos string) ([]byte, error) {
	want := "terrafy"
	if goos == "windows" {
		want = "terrafy.exe"
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if filepath.Base(f.Name) != want || f.FileInfo().IsDir() {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return readLimited(rc)
		}
		return nil, fmt.Errorf("no %s in the archive", want)
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("no %s in the archive", want)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == want {
			return readLimited(tr)
		}
	}
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBinary+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBinary {
		return nil, errors.New("the binary is too large")
	}
	return data, nil
}

// reportedVersion runs a binary's version command.
func reportedVersion(ctx context.Context, bin string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, "version", "--json").Output()
	if err != nil {
		return "", err
	}
	var info struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return "", fmt.Errorf("version output: %w", err)
	}
	return strings.TrimPrefix(info.Version, "v"), nil
}

// replace puts the new binary in place of the old in one rename. Windows
// cannot replace a running program, but it can rename it: the old one is
// moved aside and removed by the next update.
func replace(tmp, exe string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(tmp, exe)
	}
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(tmp, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	return nil
}
