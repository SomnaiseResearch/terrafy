package cli

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func init() { extraCommands = append(extraCommands, newSecretsCmd) }

func newSecretsCmd() *cobra.Command {
	var state string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "secrets [dir]",
		Short: "List the secrets a state holds in plain text, what to rotate, and how to keep each out",
		Long: "Marking a value sensitive hides it in plans and output; the state still holds it in plain text, and whoever\n" +
			"reads the state reads it. terrafy secrets lists the sensitive values a state holds (the attributes Terraform\n" +
			"marked sensitive that have a value, and sensitive outputs) without printing any of them, and says how the\n" +
			"provider version in use lets each stay out: a write-only argument (password_wo, Terraform 1.11) or an\n" +
			"ephemeral resource (Terraform 1.10). After an incident at the state's host, the list is what to rotate.\n\n" +
			"It reads the module's terraform.tfstate, or a file from terraform state pull with --state.\n" +
			"Exit codes: 0 no secrets, 2 secrets, 1 error.",
		Example: "  terrafy secrets envs/prod\n  terraform -chdir=envs/prod state pull > state.json && terrafy secrets envs/prod --state state.json",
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
			path := state
			if path == "" {
				p, ok := terraform.LocalState(abs)
				if !ok {
					return fmt.Errorf("%s has no terraform.tfstate; pull the state (terraform state pull > state.json) and pass it with --state", dir)
				}
				path = p
			}
			var loaded map[string]terraform.Loaded
			if e, _, err := engineFor(ctx, abs); err == nil && e.Schemas != nil {
				if m, err := terraform.ScanModule(abs); err == nil {
					loaded = e.Schemas.Cached(m)
				}
			}
			secrets, err := terraform.StateSecrets(path, loaded)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				data, _ := json.MarshalIndent(secrets, "", "  ")
				fmt.Fprintln(out, string(data))
			} else {
				fmt.Fprint(out, secretsReport(filepath.Base(path), secrets))
			}
			if len(secrets) > 0 {
				return exitError{code: 2}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&state, "state", "", "state file to read (default: the module's terraform.tfstate)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the secrets (addresses and paths, never values) as JSON")
	return cmd
}

func secretsReport(name string, secrets []terraform.StateSecret) string {
	var b strings.Builder
	if len(secrets) == 0 {
		fmt.Fprintf(&b, "%s holds no sensitive value.\n", name)
		return b.String()
	}
	fmt.Fprintf(&b, "%s holds %d sensitive %s in plain text:\n", name, len(secrets), plural(len(secrets), "value", "values"))
	for _, s := range secrets {
		line := "  " + s.Address
		if s.Path != "" {
			line += "  " + s.Path
		}
		if s.Fix != "" {
			line += "\n      keep it out: " + s.Fix
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\nWhoever reads the state reads these. If it was exposed (a leaked backend, an incident at the state's host), " +
		"rotate them; restrict who can read the backend and encrypt it either way.\n")
	return b.String()
}
