package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func init() { extraCommands = append(extraCommands, newDiffCmd) }

func newDiffCmd() *cobra.Command {
	var base string
	var varFiles []string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "diff [dir]",
		Short: "Show what a change does to every object of a root module, for any cloud, without credentials or state",
		Long: "A virtual plan: the root module as --base has it is applied with mocked providers into a test state, and the\n" +
			"working tree is planned against that state. Terraform itself evaluates both versions and follows moved and\n" +
			"removed blocks, so a refactor that changes nothing shows only moves, and every other change shows with the\n" +
			"arguments it changes: policy documents by statement, references that switch objects, objects a removed block\n" +
			"would destroy, data sources read with other arguments and changed outputs. It needs no credentials, no state\n" +
			"and no cloud, and works for every provider. For AWS, the real provider then plans the change offline against\n" +
			"the same state and says which updates replace an object; for other providers a real plan or terrafy rehearse\n" +
			"shows that.\n\n" +
			"Needs Terraform 1.11 or later.\n\n" +
			"Exit codes: 0 no infrastructure changes (moves and removed blocks only), 2 changes, 1 error.",
		Example: "  terrafy diff envs/prod --base origin/main\n" +
			"  terrafy diff --base HEAD                     # uncommitted changes\n" +
			"  terrafy diff envs/prod --var-file envs/prod/prod.tfvars",
		Args: cobra.MaximumNArgs(1),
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
			e, _, err := engineFor(ctx, abs)
			if err != nil {
				return err
			}
			if e.Runner == nil || e.Runner.Bin == nil {
				return errors.New("terrafy diff needs terraform 1.11 or later, which was not found")
			}
			var files []string
			for _, f := range varFiles {
				p, err := filepath.Abs(f)
				if err != nil {
					return err
				}
				if real, err := filepath.EvalSymlinks(p); err == nil {
					p = real
				}
				if _, err := os.Stat(p); err != nil {
					return fmt.Errorf("--var-file %s: %v", f, err)
				}
				files = append(files, p)
			}
			baseRoot, err := os.MkdirTemp("", "terrafy-base-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(baseRoot)
			if err := extractRevision(ctx, top, mergeBase, baseRoot); err != nil {
				return err
			}
			rel := mustRel(top, abs)
			if !asJSON {
				fmt.Fprintf(cmd.ErrOrStderr(), "Planning %s against %s (%.7s) with mocked providers...\n", filepath.ToSlash(rel), base, mergeBase)
			}
			vp, err := e.Runner.VirtualPlan(ctx, terraform.VirtualPlanOptions{HeadRoot: top, BaseRoot: baseRoot, Module: rel, VarFiles: files})
			if err != nil {
				return err
			}
			if asJSON {
				out, _ := json.MarshalIndent(vp, "", "  ")
				fmt.Fprintln(cmd.OutOrStdout(), string(out))
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Virtual plan of %s: the working tree against %s (merge base %.7s).\n\n%s", filepath.ToSlash(rel), base, mergeBase, vp.Render())
			}
			switch {
			case vp.Plan == nil:
				return exitError{code: 1}
			case vp.Changes():
				return exitError{code: 2}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main", "compare with this ref (its merge base with HEAD); HEAD shows uncommitted changes")
	cmd.Flags().StringArrayVar(&varFiles, "var-file", nil, "variable file for both versions, after terraform.tfvars and *.auto.tfvars (repeatable)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the virtual plan as JSON")
	return cmd
}
