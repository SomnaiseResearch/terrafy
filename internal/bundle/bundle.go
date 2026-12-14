// Package bundle activates only in distribution builds. A source build
// never trusts executables just because they are adjacent to terra.
package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Digest is populated by the distribution build.
var Digest string
var root string
var files map[string]string

func Activate() error {
	if Digest == "" {
		return nil
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	root = filepath.Dir(path)
	data, err := os.ReadFile(filepath.Join(root, "manifest.json"))
	if err != nil {
		return errors.New("Terra distribution is incomplete. Keep terra alongside manifest.json and libexec")
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != Digest {
		return errors.New("bundle manifest checksum mismatch")
	}
	if err := json.Unmarshal(data, &files); err != nil {
		return err
	}
	for _, name := range []string{"terraform", "trivy", "tfsec", "tflint", "kics", "terrascan", "gitleaks", "conftest", "checkov"} {
		info, err := os.Lstat(filepath.Join(root, "libexec", name))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			return fmt.Errorf("bundle is missing executable %s", name)
		}
	}
	for k, v := range map[string]string{
		"PATH":                     filepath.Join(root, "libexec") + string(os.PathListSeparator) + os.Getenv("PATH"),
		"TERRA_KICS_ASSETS":        filepath.Join(root, "support", "kics"),
		"TERRA_TERRASCAN_POLICIES": filepath.Join(root, "support", "terrascan"),
	} {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}

// Check verifies every packaged file against the embedded manifest hash.
func Check() (string, error) {
	if Digest == "" {
		return "", errors.New("source build uses tools on PATH. Only bundled releases have a manifest")
	}
	for path, want := range files {
		if !filepath.IsLocal(path) {
			return "", errors.New("nonlocal manifest entry")
		}
		file := filepath.Join(root, path)
		meta, err := os.Lstat(file)
		if err != nil {
			return "", err
		}
		h := sha256.New()
		switch {
		case meta.Mode().IsRegular():
			f, err := os.Open(file)
			if err != nil {
				return "", err
			}
			_, err = io.Copy(h, f)
			f.Close()
			if err != nil {
				return "", err
			}
		case meta.Mode()&os.ModeSymlink != 0:
			dest, err := os.Readlink(file)
			if err != nil {
				return "", err
			}
			_, _ = io.WriteString(h, "symlink:"+dest)
		default:
			return "", fmt.Errorf("unexpected file type for %s", path)
		}
		if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), want) {
			return "", fmt.Errorf("checksum mismatch for %s", path)
		}
	}
	return fmt.Sprintf("Verified %d bundled files against the embedded manifest.", len(files)), nil
}
