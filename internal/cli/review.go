package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terra/internal/agent"
	"github.com/SomnaiseResearch/terra/internal/brand"
	"github.com/SomnaiseResearch/terra/internal/tftools"
)

func init() { extraCommands = append(extraCommands, newReviewCmd) }

// reviewStage is one gate stage of one module.
type reviewStage struct{ name, status, detail string }

func newReviewCmd() *cobra.Command {
	var base, pr string
	var post bool
	cmd := &cobra.Command{
		Use:   "review",
		Short: "Check the Terraform modules a branch changes and write a pull request summary (no model needed)",
		Long: "Finds the modules with .tf files changed since --base, runs the quality gate on them (schema, validate,\n" +
			"offline plan, structure, policies and scanners) and prints a Markdown summary. With --post it is added to\n" +
			"the pull request as a comment through the gh CLI. Exit code 2 when something blocks.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			files, err := changedTerraformFiles(ctx, base)
			if err != nil {
				return err
			}
			e, env, err := engineFor(ctx, ".")
			if err != nil {
				return err
			}
			byDir := map[string][]string{}
			for _, f := range files {
				abs, _ := filepath.Abs(f)
				if _, err := os.Stat(abs); err != nil {
					continue // deleted
				}
				byDir[filepath.Dir(abs)] = append(byDir[filepath.Dir(abs)], abs)
			}
			dirs := make([]string, 0, len(byDir))
			for d := range byDir {
				dirs = append(dirs, d)
			}
			sort.Strings(dirs)

			var b strings.Builder
			fmt.Fprintf(&b, "## %s review\n\n", brand.Name)
			if len(dirs) == 0 {
				b.WriteString("No Terraform files changed.\n")
			}
			blocking := false
			g := &tftools.Gate{E: e, Env: env}
			for _, dir := range dirs {
				var stages []reviewStage
				text, ok := g.CheckModule(ctx, dir, byDir[dir], func(ev agent.Event) {
					if ev.Kind == agent.EvGate && ev.GateStatus != "running" && ev.GateStage != "done" {
						stages = append(stages, reviewStage{ev.GateStage, ev.GateStatus, ev.Text})
					}
				})
				if !ok {
					blocking = true
				}
				rel := env.Rel(dir)
				mark := "✅"
				if !ok {
					mark = "❌"
				}
				fmt.Fprintf(&b, "### %s `%s`\n\n", mark, rel)
				var chips []string
				for _, s := range stages {
					icon := map[string]string{"pass": "✅", "fail": "❌", "skip": "➖", "note": "💡"}[s.status]
					chips = append(chips, icon+" "+s.name)
				}
				if len(chips) > 0 {
					b.WriteString(strings.Join(chips, " · ") + "\n\n")
				}
				var must, notes []string
				for _, line := range strings.Split(text, "\n") {
					line = strings.TrimSpace(line)
					switch {
					case strings.HasPrefix(line, "MUST FIX: "):
						must = append(must, strings.TrimPrefix(line, "MUST FIX: "))
					case strings.HasPrefix(line, "note: "):
						notes = append(notes, strings.TrimPrefix(line, "note: "))
					}
				}
				if len(must) > 0 {
					b.WriteString("**Must fix**\n\n")
					for _, m := range must {
						b.WriteString("- " + m + "\n")
					}
					b.WriteString("\n")
				}
				if len(notes) > 0 {
					fmt.Fprintf(&b, "<details><summary>%d suggestion(s)</summary>\n\n", len(notes))
					for _, n := range notes {
						b.WriteString("- " + n + "\n")
					}
					b.WriteString("\n</details>\n\n")
				}
			}
			fmt.Fprintf(&b, "<sub>%s checks: provider schema, terraform validate, offline plan with mocked providers, structure, built-in policies and installed scanners.</sub>\n", brand.Name)
			report := b.String()
			fmt.Print(report)
			if post {
				if err := postComment(ctx, pr, report); err != nil {
					return err
				}
			}
			if blocking {
				return exitError{code: 2}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main", "compare against this ref (merge base)")
	cmd.Flags().BoolVar(&post, "post", false, "post the summary to the pull request with gh")
	cmd.Flags().StringVar(&pr, "pr", "", "pull request number for --post (default: the current branch's)")
	return cmd
}

// changedTerraformFiles lists .tf files changed between the merge base of
// base and the working tree.
func changedTerraformFiles(ctx context.Context, base string) ([]string, error) {
	mb, err := exec.CommandContext(ctx, "git", "merge-base", base, "HEAD").Output()
	if err != nil {
		return nil, fmt.Errorf("git merge-base %s HEAD: %w", base, err)
	}
	out, err := exec.CommandContext(ctx, "git", "diff", "--name-only", strings.TrimSpace(string(mb))).Output()
	if err != nil {
		return nil, fmt.Errorf("git diff: %w", err)
	}
	var files []string
	for _, f := range strings.Split(string(out), "\n") {
		if strings.HasSuffix(f, ".tf") {
			files = append(files, f)
		}
	}
	return files, nil
}

func postComment(ctx context.Context, pr, body string) error {
	tmp, err := os.CreateTemp("", "terrafy-review-*.md")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(body); err != nil {
		return err
	}
	tmp.Close()
	args := []string{"pr", "comment"}
	if pr != "" {
		args = append(args, pr)
	}
	args = append(args, "--body-file", tmp.Name())
	c := exec.CommandContext(ctx, "gh", args...)
	c.Stdout, c.Stderr = os.Stderr, os.Stderr
	return c.Run()
}
