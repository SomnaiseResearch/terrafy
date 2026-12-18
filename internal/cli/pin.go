package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func init() { extraCommands = append(extraCommands, newPinCmd) }

// lockPlatforms are the platforms a team's lock file usually needs.
var lockPlatforms = []string{"linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64"}

func newPinCmd() *cobra.Command {
	var check, asJSON bool
	cmd := &cobra.Command{
		Use:   "pin [dir]",
		Short: "Pin module sources to commits and exact versions, and find lock files that lack platforms",
		Long: "Root modules that follow a git tag or branch, or a range of registry versions, can get other code on the\n" +
			"next init: a tag can be moved, and the lock file locks providers, not modules. terrafy pin resolves each git\n" +
			"ref to its commit (git ls-remote) and each registry range to the version init installed or the newest one\n" +
			"that matches, and writes them into the module calls with a comment that says what they followed. Child\n" +
			"modules keep their ranges; their callers decide.\n\n" +
			"It also lists lock files whose providers have checksums for this platform only (installed from a cache or\n" +
			"a mirror), on which terraform init fails elsewhere, with the command that adds the other platforms.\n\n" +
			"--check changes nothing and exits with 2 when something is not pinned.",
		Example: "  terrafy pin             # pin every root module below the current directory\n  terrafy pin --check     # in CI",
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
			ws, err := terraform.Scan(abs)
			if err != nil {
				return err
			}
			e, _, err := engineFor(ctx, abs)
			if err != nil {
				return err
			}
			plan := terraform.PlanPins(ctx, ws, e.Registry, terraform.LsRemote)
			plan.Locks = terraform.LockGaps(ws, len(lockPlatforms))
			out := cmd.OutOrStdout()
			if asJSON {
				data, _ := json.MarshalIndent(plan, "", "  ")
				fmt.Fprintln(out, string(data))
			} else {
				fmt.Fprint(out, pinReport(plan, check))
			}
			if !check && len(plan.Changes) > 0 {
				if err := terraform.ApplyPins(ws.Root, plan.Changes); err != nil {
					return err
				}
			}
			if check && (len(plan.Changes) > 0 || len(plan.Locks) > 0) {
				return exitError{code: 2}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "change nothing; exit with 2 when a module source or lock file is not pinned")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as JSON")
	return cmd
}

// pinReport renders what pinning changes, skipped and found in lock files.
func pinReport(p *terraform.PinPlan, check bool) string {
	var b strings.Builder
	verb := "Pinned"
	if check {
		verb = "Not pinned"
	}
	if len(p.Changes) > 0 {
		fmt.Fprintf(&b, "%s (%d):\n", verb, len(p.Changes))
		for _, c := range p.Changes {
			fmt.Fprintf(&b, "  %s:%d module %q followed %s: %s = %q\n", c.File, c.Line, c.Module, c.Why, c.Attr, c.To)
			if c.Note != "" {
				fmt.Fprintf(&b, "    %s\n", c.Note)
			}
		}
	}
	for _, s := range p.Skipped {
		fmt.Fprintf(&b, "  cannot pin %s\n", s)
	}
	if len(p.Locks) > 0 {
		b.WriteString("Lock files with checksums for one platform only (terraform init fails on the others):\n")
		for _, l := range p.Locks {
			fmt.Fprintf(&b, "  %s: %s\n", l.File, strings.Join(l.Providers, ", "))
		}
		b.WriteString("  Run in each module and commit the lock file: terraform providers lock")
		for _, pl := range lockPlatforms {
			b.WriteString(" -platform=" + pl)
		}
		b.WriteString("\n")
	}
	if len(p.Changes) == 0 && len(p.Skipped) == 0 && len(p.Locks) == 0 {
		fmt.Fprintf(&b, "Everything is pinned: %d module source(s) follow a commit or an exact version.\n", p.Pinned)
	} else if p.Pinned > 0 {
		fmt.Fprintf(&b, "%d module source(s) were pinned already.\n", p.Pinned)
	}
	return b.String()
}
