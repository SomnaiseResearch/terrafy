package cli

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
	"github.com/SomnaiseResearch/terrafy/internal/selfupdate"
)

func init() { extraCommands = append(extraCommands, newUpdateCmd) }

func newUpdateCmd() *cobra.Command {
	var check, force bool
	var tag string
	cmd := &cobra.Command{
		Use:     "update",
		Aliases: []string{"self-update"},
		Short:   "Update terrafy to the latest release",
		Long: "Replace this terrafy binary with the latest release from GitHub, or with --version a given one. The archive for " +
			"this platform is checked against the release's checksums.txt, and the new binary must run and report its version " +
			"before it takes the old one's place in one rename; on any problem nothing changes.\n\n" +
			"--check only says whether a newer release exists and exits with 2 when one does. Provider upgrades are terrafy upgrade.",
		Example: "  terrafy update                    # to the latest release\n" +
			"  terrafy update --check            # is there a newer one?\n" +
			"  terrafy update --version v0.4.0   # a given release (--force to go back)",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			client := &http.Client{Timeout: 3 * time.Minute}
			cur := buildinfo.Get().Version
			r, err := selfupdate.Find(cmd.Context(), client, tag)
			if err != nil {
				return err
			}
			cmp, _ := selfupdate.Compare(cur, r.Tag)
			switch {
			case cmp == 0 && !force:
				fmt.Fprintf(out, "terrafy %s is the latest release.\n", r.Version())
				if tag != "" {
					fmt.Fprintf(out, "terrafy %s is already installed.\n", r.Version())
				}
				return nil
			case cmp < 0 && tag == "" && !force:
				fmt.Fprintf(out, "This terrafy (%s) is newer than the latest release (%s).\n", cur, r.Version())
				return nil
			}
			if check {
				fmt.Fprintf(out, "terrafy %s is available (this is %s): run terrafy update.\n", r.Version(), cur)
				if r.URL != "" {
					fmt.Fprintln(out, "Release notes: "+r.URL)
				}
				return exitError{code: 2}
			}
			if cmp < 0 && !force {
				return fmt.Errorf("%s is older than this terrafy (%s); pass --force to go back to it", r.Tag, cur)
			}
			exe, err := selfupdate.Executable()
			if err != nil {
				return err
			}
			if m := selfupdate.Managed(exe); m != "" && !force {
				return fmt.Errorf("%s manages %s: update terrafy with %s's own upgrade command (or pass --force to replace it anyway)", m, exe, m)
			}
			fmt.Fprintf(out, "terrafy %s -> %s\n", cur, r.Version())
			if err := selfupdate.Install(cmd.Context(), client, r, exe, func(s string) { fmt.Fprintln(out, s) }); err != nil {
				return err
			}
			fmt.Fprintf(out, "Installed %s (%s).\n", exe, r.Version())
			printNotes(out, r)
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "only say whether a newer release exists; exit with 2 when one does")
	cmd.Flags().StringVar(&tag, "version", "", "install this release (v0.4.0) instead of the latest")
	cmd.Flags().BoolVar(&force, "force", false, "install even when the release is not newer, or a package manager owns the binary")
	return cmd
}

// printNotes shows the first changes of a release and where to read all.
func printNotes(out io.Writer, r *selfupdate.Release) {
	var bullets []string
	for _, line := range strings.Split(r.Body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		if len(line) > 110 {
			line = strings.TrimSpace(line[:107]) + "..."
		}
		bullets = append(bullets, line)
		if len(bullets) == 8 {
			break
		}
	}
	if len(bullets) > 0 {
		fmt.Fprintln(out, "\nNew in "+r.Version()+":")
		for _, b := range bullets {
			fmt.Fprintln(out, "  "+b)
		}
	}
	if r.URL != "" {
		fmt.Fprintln(out, "\nAll changes: "+r.URL)
	}
}
