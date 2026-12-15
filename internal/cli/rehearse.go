package cli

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

	"github.com/spf13/cobra"
)

func init() { extraCommands = append(extraCommands, newRehearseCmd) }

func newRehearseCmd() *cobra.Command {
	var base, engine string
	cmd := &cobra.Command{
		Use:   "rehearse [dir]",
		Short: "Apply the base version in the local sandbox, then the change on top, to see what it does to deployed objects",
		Long: "Rehearses a change before it merges: the module as --base has it is applied in the local AWS emulator, then the\n" +
			"working tree is planned and applied on top of the state the base left, planned once more and everything is destroyed.\n" +
			"This shows what the change does to infrastructure that already exists (forced replacements, failures only an apply\n" +
			"finds, perpetual diffs), which a plan of the change alone cannot. AWS modules only; real accounts are never used.\n\n" +
			"Exit codes: 0 the change applies and replaces or deletes nothing critical, 2 it does or fails to apply, 1 error.",
		Example: "  terrafy rehearse envs/dev --base origin/main",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			abs, err := dirArg(dir)
			if err != nil {
				return err
			}
			top, mergeBase, err := gitMergeBase(ctx, abs, base)
			if err != nil {
				return err
			}
			// git names the top level with symlinks resolved (/private/var on
			// macOS), so the module path must be resolved the same way.
			if real, err := filepath.EvalSymlinks(abs); err == nil {
				abs = real
			}
			e, _, err := engineFor(ctx, top)
			if err != nil {
				return err
			}
			baseRoot, err := os.MkdirTemp("", "terrafy-base-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(baseRoot)
			if err := extractRevision(ctx, top, mergeBase, baseRoot); err != nil {
				return err
			}
			if _, err := os.Stat(filepath.Join(baseRoot, mustRel(top, abs))); err != nil {
				return fmt.Errorf("%s does not exist at %s yet, so there is no deployed version to rehearse on; sandbox_apply tests a new module", mustRel(top, abs), base)
			}
			res, err := e.Rehearse(ctx, top, abs, baseRoot, engine, func(s string) { fmt.Fprint(os.Stderr, s) })
			if err != nil {
				return err
			}
			fmt.Println(res.Summary())
			switch {
			case !res.BaseApplied:
				return exitError{code: 1}
			case res.Risky():
				return exitError{code: 2}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main", "the deployed version: rehearse the change on top of this ref (merge base)")
	cmd.Flags().StringVar(&engine, "engine", "", "sandbox engine (floci, moto, localstack, aws-emulator; default from the configuration)")
	return cmd
}

func mustRel(top, abs string) string {
	rel, err := filepath.Rel(top, abs)
	if err != nil {
		return abs
	}
	return rel
}

// gitMergeBase returns the top level of the repository dir is in and the
// merge base of base and HEAD.
func gitMergeBase(ctx context.Context, dir, base string) (top, mergeBase string, err error) {
	git := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
		return strings.TrimSpace(string(out)), err
	}
	if _, err := exec.LookPath("git"); err != nil {
		return "", "", errors.New("terrafy rehearse needs git, which is not installed")
	}
	if top, err = git("rev-parse", "--show-toplevel"); err != nil {
		return "", "", errors.New("terrafy rehearse compares with --base, so it runs in a git repository, and this directory is not in one")
	}
	if _, err := git("rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		return "", "", fmt.Errorf("--base %s is not a commit, branch or tag of this repository", base)
	}
	if mergeBase, err = git("merge-base", base, "HEAD"); err != nil {
		return "", "", fmt.Errorf("--base %s and HEAD have no commit in common", base)
	}
	return filepath.Clean(top), mergeBase, nil
}

// extractRevision writes the files of a revision into dst.
func extractRevision(ctx context.Context, top, rev, dst string) error {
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
