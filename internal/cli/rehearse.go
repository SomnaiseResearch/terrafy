package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/gitrev"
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
	return gitrev.MergeBase(ctx, dir, base)
}

// extractRevision writes the files of a revision into dst.
func extractRevision(ctx context.Context, top, rev, dst string) error {
	return gitrev.Extract(ctx, top, rev, dst)
}
