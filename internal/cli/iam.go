package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/sandbox"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func init() { extraCommands = append(extraCommands, newIAMCmd) }

func newIAMCmd() *cobra.Command {
	var engine, out string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "iam [dir]",
		Short: "Write the IAM policies a pipeline needs to plan, apply and destroy a module, recorded in the sandbox",
		Long: "Applies a copy of the AWS root module in the local sandbox, plans it again and destroys it, with the AWS\n" +
			"provider's request log on. Every request names its service and operation; the AWS service reference names the\n" +
			"actions that authorize each operation (HeadBucket is authorized by s3:ListBucket). The result is three policies:\n" +
			"a read-only plan role, an apply role and a destroy role, the last two with the plan's reads.\n\n" +
			"Resources are \"*\": the log names operations, not the objects they touched. The emulator answers like AWS for\n" +
			"what it implements; a real account can need more (KMS for encrypted resources, iam:PassRole), so test the role\n" +
			"once there. No real account is used. Needs Docker.",
		Example: "  terrafy iam envs/dev\n  terrafy iam envs/dev --out policies   # plan.json, apply.json and destroy.json",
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
			e, _, err := engineFor(ctx, abs)
			if err != nil {
				return err
			}
			if e.Runner.Bin == nil {
				return terraform.ErrNotFound
			}
			m, err := terraform.ScanModule(abs)
			if err != nil || len(m.Files) == 0 {
				return fmt.Errorf("%s has no Terraform files", dir)
			}
			if other := sandbox.Unsupported(m); len(other) > 0 {
				return fmt.Errorf("the sandbox emulates AWS only, and this module uses %s", strings.Join(other, ", "))
			}
			progress := func(s string) { fmt.Fprint(cmd.ErrOrStderr(), s) }
			roles, res, err := e.SandboxRoles(ctx, e.Root, abs, engine, func(s string) {
				if !strings.HasSuffix(s, "\n") {
					s += "\n"
				}
				progress(s)
			})
			if err != nil {
				if res != nil && res.ApplyLog != "" {
					fmt.Fprintln(cmd.ErrOrStderr(), lastLines(res.ApplyLog, 12))
				}
				return err
			}
			if out != "" {
				if err := os.MkdirAll(out, 0o755); err != nil {
					return err
				}
				for name, actions := range map[string][]string{"plan": roles.Plan, "apply": roles.Apply, "destroy": roles.Destroy} {
					sid := "Terrafy" + strings.ToUpper(name[:1]) + name[1:]
					if err := os.WriteFile(filepath.Join(out, name+".json"), []byte(sandbox.PolicyJSON(sid, actions)+"\n"), 0o644); err != nil {
						return err
					}
				}
			}
			if asJSON {
				data, _ := json.MarshalIndent(roles, "", "  ")
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), roles.Summary())
			if out != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "\nWrote plan.json, apply.json and destroy.json to %s.\n", out)
			}
			if len(roles.Apply) == 0 {
				return errors.New("no AWS request was recorded: the provider's log format may have changed")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&engine, "engine", "", "sandbox engine (floci, moto, localstack, aws-emulator; default from the configuration)")
	cmd.Flags().StringVar(&out, "out", "", "also write the policies as plan.json, apply.json and destroy.json to this directory")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the actions of each role as JSON")
	return cmd
}
