package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/split"
)

func init() { extraCommands = append(extraCommands, newSplitCmd) }

func newSplitCmd() *cobra.Command {
	var moves []string
	var to, state string
	var write, asJSON, noProof bool
	cmd := &cobra.Command{
		Use:   "split [dir] --move <resources> --to <dir>",
		Short: "Move part of a root module into a new root module, with removed and import blocks, proven to change nothing",
		Long: "Big states plan slowly and make every change risky. terrafy split moves resources and module calls (globs\n" +
			"allowed) into a new root module: the data sources, locals and variables they use come along; values that\n" +
			"cross between the two become outputs on one side and terraform_remote_state reads on the other (a split\n" +
			"where each side would read the other is refused); the old root gets removed blocks with destroy = false,\n" +
			"the new one import blocks for every instance in the state, by resource identity where the provider records\n" +
			"one (Terraform 1.12 or later), and a backend with its own key.\n\n" +
			"Then it proves the split in a scratch copy: both root modules validate, and with a state, the state split in\n" +
			"two plans offline with no change on either side (AWS; nothing reaches a cloud).\n\n" +
			"Without --write it only shows the plan. Apply the side that writes the shared outputs first; the summary\n" +
			"says which. Exit codes: 0 proven, 2 a problem or a change, 1 error.",
		Example: "  terrafy split envs/prod --move 'module.network' --to envs/prod-network\n" +
			"  terrafy split envs/prod --move aws_vpc.main --move 'aws_subnet.*' --to envs/network --write\n" +
			"  terraform -chdir=envs/prod state pull > state.json && terrafy split envs/prod --move module.db --to envs/db --state state.json",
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
			if to == "" {
				return fmt.Errorf("--to names the directory of the new root module")
			}
			e, _, err := engineFor(ctx, abs)
			if err != nil {
				return err
			}
			toAbs, err := filepath.Abs(to)
			if err != nil {
				return err
			}
			if r, err := filepath.Rel(e.Root, toAbs); err != nil || strings.HasPrefix(r, "..") {
				return fmt.Errorf("--to %s is outside the project %s: the new root module belongs next to the old one", to, e.Root)
			}
			plan, err := split.Analyze(split.Options{Dir: abs, Move: moves, To: to, State: state})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			var proof *split.Proof
			if len(plan.Problems) == 0 && !noProof {
				if e.Runner.Bin != nil {
					root := commonRoot(e.Root, plan.Dir, plan.To)
					fmt.Fprintln(cmd.ErrOrStderr(), "Checking the split in a scratch copy...")
					if proof, err = split.Prove(ctx, e.Runner, root, plan); err != nil {
						return err
					}
				}
			}
			if asJSON {
				data, _ := json.MarshalIndent(map[string]any{"plan": plan, "proof": proof}, "", "  ")
				fmt.Fprintln(out, string(data))
			} else {
				fmt.Fprint(out, splitReport(plan, proof, write))
			}
			if len(plan.Problems) > 0 || (proof != nil && (!proof.Valid || len(proof.Changes) > 0)) {
				return exitError{code: 2}
			}
			if write {
				paths := make([]string, 0, len(plan.Files))
				for p := range plan.Files {
					paths = append(paths, p)
				}
				sort.Strings(paths)
				for _, p := range paths {
					if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
						return err
					}
					if err := os.WriteFile(p, plan.Files[p], 0o644); err != nil {
						return err
					}
				}
				fmt.Fprintf(out, "\nWrote %d files.\n", len(paths))
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&moves, "move", nil, "resource or module call to move, globs allowed (repeatable)")
	cmd.Flags().StringVar(&to, "to", "", "directory of the new root module")
	cmd.Flags().StringVar(&state, "state", "", "state file to read the instances from (default: the module's terraform.tfstate)")
	cmd.Flags().BoolVar(&write, "write", false, "write the files (default: show the plan only)")
	cmd.Flags().BoolVar(&noProof, "no-proof", false, "skip validating and planning the split in a scratch copy")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the plan and the proof as JSON")
	return cmd
}

// commonRoot is the directory that holds the project and both modules.
func commonRoot(paths ...string) string {
	root := filepath.Clean(paths[0])
	for _, p := range paths[1:] {
		p = filepath.Clean(p)
		for !strings.HasPrefix(p+string(filepath.Separator), root+string(filepath.Separator)) && root != filepath.Dir(root) {
			root = filepath.Dir(root)
		}
	}
	return root
}

// splitReport renders a split for a person.
func splitReport(p *split.Plan, proof *split.Proof, wrote bool) string {
	var b strings.Builder
	cwd, _ := os.Getwd()
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = real
	}
	rel := func(path string) string {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		} else if real, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
			path = filepath.Join(real, filepath.Base(path))
		}
		if r, err := filepath.Rel(cwd, path); err == nil && !strings.HasPrefix(r, "..") {
			return r
		}
		return path
	}
	fmt.Fprintf(&b, "Split %s: %d to %s\n", rel(p.Dir), len(p.Moved), rel(p.To))
	for _, m := range p.Moved {
		fmt.Fprintf(&b, "  → %s\n", m)
	}
	if len(p.Copied) > 0 {
		fmt.Fprintf(&b, "Copied along, since the moved blocks use them: %s\n", strings.Join(p.Copied, ", "))
	}
	if len(p.MovedOutputs) > 0 {
		fmt.Fprintf(&b, "Outputs that move along (readers of the old state must read the new one): %s\n", strings.Join(p.MovedOutputs, ", "))
	}
	if len(p.Links) > 0 {
		b.WriteString("Values that cross between the states:\n")
		for _, l := range p.Links {
			from, reader := rel(p.To), rel(p.Dir)
			if !l.ToNew {
				from, reader = reader, from
			}
			fmt.Fprintf(&b, "  %s (output %s of %s) read by %s in %s\n", l.Ref, l.Output, from, strings.Join(l.By, ", "), reader)
		}
	}
	if len(p.Imports) > 0 {
		byIdentity := 0
		for _, i := range p.Imports {
			if len(i.Identity) > 0 {
				byIdentity++
			}
		}
		fmt.Fprintf(&b, "Import blocks: %d (%d by resource identity, %d by ID) from %s\n", len(p.Imports), byIdentity, len(p.Imports)-byIdentity, rel(p.StateFile))
	}
	for _, problem := range p.Problems {
		fmt.Fprintf(&b, "PROBLEM: %s\n", problem)
	}
	for _, n := range p.Notes {
		fmt.Fprintf(&b, "Note: %s\n", n)
	}
	if proof != nil {
		switch {
		case !proof.Valid:
			b.WriteString("\nThe split does not validate:\n")
			for _, e := range proof.Errors {
				b.WriteString("  " + e + "\n")
			}
		case proof.Planned && len(proof.Changes) == 0:
			b.WriteString("\nProven: both root modules validate, and planned offline against the state split in two, neither changes anything.\n")
		case proof.Planned:
			b.WriteString("\nThe plans against the split state would change:\n")
			for _, c := range proof.Changes {
				b.WriteString("  " + c + "\n")
			}
		default:
			fmt.Fprintf(&b, "\nBoth root modules validate; %s.\n", proof.Skipped)
		}
	}
	if len(p.Problems) == 0 {
		first, second := rel(p.To), rel(p.Dir)
		for _, l := range p.Links {
			if !l.ToNew {
				first, second = second, first
				break
			}
		}
		if !wrote {
			b.WriteString("\nNothing written: run again with --write.\n")
		}
		fmt.Fprintf(&b, "\nThen: terraform init in %s, plan both (the new root only imports, the old one only forgets), apply %s first, then %s.\n", rel(p.To), first, second)
	}
	return b.String()
}
