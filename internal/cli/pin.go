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
			"A lock file that cannot be read or parsed, or whose hashes are not checksums (such as a number or a null), is\n" +
			"named with its problems and never passes; terraform init rejects it too.\n\n" +
			"--check changes nothing. It exits with 0 when every module source and lock file was checked and is pinned, 2\n" +
			"when something is not pinned or a lock file lacks platforms, and 1 when the check is incomplete: a module call\n" +
			"whose ref or version could not be resolved (git or the registry did not answer, or no version matches) or a\n" +
			"lock file that cannot be checked. When both apply, it exits with 2, since terrafy pin can fix what it found;\n" +
			"the output still says that the check is incomplete, and --json reports \"complete\": false.",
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
			plan.Locks, plan.LockErrors = terraform.LockGaps(ws, len(lockPlatforms))
			out := cmd.OutOrStdout()
			if asJSON {
				fmt.Fprintln(out, pinJSON(plan))
			} else {
				fmt.Fprint(out, pinReport(plan, check))
			}
			if !check && len(plan.Changes) > 0 {
				if err := terraform.ApplyPins(ws.Root, plan.Changes); err != nil {
					return err
				}
			}
			if code := pinCheckExit(plan); check && code != 0 {
				return exitError{code: code}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "change nothing; exit with 2 when a module source or lock file is not pinned, 1 when the check is incomplete")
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
	if len(p.LockErrors) > 0 {
		b.WriteString("Lock files that cannot be checked (terraform init rejects them too):\n")
		for _, l := range p.LockErrors {
			for _, problem := range l.Problems {
				fmt.Fprintf(&b, "  %s: %s\n", l.File, problem)
			}
		}
	}
	if len(p.Changes) == 0 && len(p.Skipped) == 0 && len(p.Locks) == 0 && len(p.LockErrors) == 0 {
		fmt.Fprintf(&b, "Everything is pinned: %d module source(s) follow a commit or an exact version.\n", p.Pinned)
	} else if p.Pinned > 0 {
		fmt.Fprintf(&b, "%d module source(s) were pinned already.\n", p.Pinned)
	}
	if missing := pinUnchecked(p); len(missing) > 0 {
		what := "Pinning"
		if check {
			what = "The check"
		}
		fmt.Fprintf(&b, "%s is incomplete: %s.\n", what, strings.Join(missing, " and "))
	}
	return b.String()
}

// pinUnchecked names what pinning could not look at: module calls whose
// ref or version could not be resolved, and lock files that cannot be
// read or checked. Empty means the result covers everything.
func pinUnchecked(p *terraform.PinPlan) []string {
	var out []string
	if n := len(p.Skipped); n > 0 {
		out = append(out, fmt.Sprintf("%d module call(s) could not be resolved", n))
	}
	if n := len(p.LockErrors); n > 0 {
		out = append(out, fmt.Sprintf("%d lock file(s) could not be checked", n))
	}
	return out
}

// pinCheckExit is the exit code of pin --check: 2 when a module source or
// a lock file needs a change, else 1 when the check is incomplete, else 0.
// A needed change wins over an incomplete check: it holds whatever the
// rest would show, and terrafy pin can act on it. The report and the JSON
// still say that the check is incomplete.
func pinCheckExit(p *terraform.PinPlan) int {
	switch {
	case len(p.Changes) > 0 || len(p.Locks) > 0:
		return 2
	case len(pinUnchecked(p)) > 0:
		return 1
	}
	return 0
}

// pinJSON renders the plan as JSON, with complete set to false when
// something could not be checked.
func pinJSON(p *terraform.PinPlan) string {
	data, _ := json.MarshalIndent(struct {
		*terraform.PinPlan
		Complete bool `json:"complete"`
	}{p, len(pinUnchecked(p)) == 0}, "", "  ")
	return string(data)
}
