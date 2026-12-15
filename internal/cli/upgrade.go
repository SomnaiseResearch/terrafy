package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"charm.land/lipgloss/v2"
	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/tftools"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
	"github.com/SomnaiseResearch/terrafy/internal/upgrade"
)

func init() { extraCommands = append(extraCommands, newUpgradeCmd) }

func newUpgradeCmd() *cobra.Command {
	var to string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "upgrade <provider> [dir]",
		Short: "Show what upgrading a provider breaks in a module, before anything changes",
		Long: "Checks the module against the schema of the provider version it uses and of the target version, and lists what only the\n" +
			"target reports: resource types and arguments it removed, arguments it now requires, deprecations, with the provider's\n" +
			"upgrade guide. Nothing in the module changes; the target version is loaded in a scratch directory.\n\n" +
			"Inside the interface, /upgrade <provider> [version] has the agent do the upgrade with this list.\n\n" +
			"Exit codes: 0 the code needs no change, 2 the code must change, 1 error.",
		Example: "  terrafy upgrade aws --to 6\n  terrafy upgrade hashicorp/google modules/network --to latest --json",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) > 1 {
				dir = args[1]
			}
			if _, err := upgrade.Constraint(to); err != nil {
				return err
			}
			e, env, err := engineFor(cmd.Context(), dir)
			if err != nil {
				return err
			}
			if !asJSON {
				t := ui.Current()
				env.Emit = func(p tools.Progress) {
					lipgloss.Fprint(os.Stderr, t.Faint.Render(p.Text))
				}
			}
			raw, _ := json.Marshal(map[string]any{"provider": args[0], "to": to})
			res := tftools.UpgradeTool{E: e}.Run(cmd.Context(), env, raw)
			if res.IsError {
				return fmt.Errorf("%s", res.Content)
			}
			r, _ := res.Display.(*upgrade.Report)
			if r == nil {
				return fmt.Errorf("no report")
			}
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				if err := enc.Encode(r); err != nil {
					return err
				}
			} else {
				fmt.Print(r.Text())
			}
			if r.Breaking() > 0 {
				return exitError{code: 2}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "target version: latest (default), 6, 6.2, 6.2.1 or a constraint such as \"~> 6.0\"")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the report as JSON")
	return cmd
}
