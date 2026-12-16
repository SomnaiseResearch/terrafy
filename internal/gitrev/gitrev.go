// Package gitrev reads revisions of the git repository a project is in:
// the merge base with another branch and the files of a revision, so
// commands can compare a change with the version before it.
package gitrev

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// MergeBase returns the top level of the repository dir is in and the
// merge base of base and HEAD.
func MergeBase(ctx context.Context, dir, base string) (top, mergeBase string, err error) {
	git := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
		return strings.TrimSpace(string(out)), err
	}
	if _, err := exec.LookPath("git"); err != nil {
		return "", "", errors.New("comparing with a base version needs git, which is not installed")
	}
	if top, err = git("rev-parse", "--show-toplevel"); err != nil {
		return "", "", errors.New("the base version is a git revision, and this directory is not in a git repository")
	}
	if _, err := git("rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		return "", "", fmt.Errorf("--base %s is not a commit, branch or tag of this repository", base)
	}
	if mergeBase, err = git("merge-base", base, "HEAD"); err != nil {
		return "", "", fmt.Errorf("--base %s and HEAD have no commit in common", base)
	}
	return filepath.Clean(top), mergeBase, nil
}

// Extract writes the files of a revision into dst. Names that would leave
// dst are skipped.
func Extract(ctx context.Context, top, rev, dst string) error {
	cmd := exec.CommandContext(ctx, "git", "-C", top, "archive", "--format=tar", rev)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	tr := tar.NewReader(out)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = cmd.Wait()
			return fmt.Errorf("reading git archive: %w", err)
		}
		// Only names inside dst: no "..", no absolute paths.
		if !filepath.IsLocal(h.Name) {
			continue
		}
		target := filepath.Join(dst, filepath.FromSlash(h.Name))
		if !strings.HasPrefix(target, filepath.Clean(dst)+string(os.PathSeparator)) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		}
	}
	return cmd.Wait()
}
