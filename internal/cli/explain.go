package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

func init() { extraCommands = append(extraCommands, newExplainCmd) }

func newExplainCmd() *cobra.Command {
	var base string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "explain <plan.json> [dir]",
		Short: "Group a plan's changes by the part of the branch that causes them, the unexplained ones first",
		Long: "Reads a plan (terraform show -json tfplan) and the change since --base, and attributes every change of the plan\n" +
			"to its cause: a resource block the branch changed, a variable or local value it uses (directly, through other\n" +
			"locals, or set in a .tfvars file), the inputs of a module call, or a local module's source. Changes no part of\n" +
			"the branch explains come first: drift, a new provider default or an upstream module version. A reviewer reads\n" +
			"a few causes instead of hundreds of changes.\n\n" +
			"Exit codes: 0 every change is explained, 2 some are not, 1 error.",
		Example: "  terraform plan -out=tfplan && terraform show -json tfplan > plan.json\n  terrafy explain plan.json --base origin/main",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			dir := "."
			if len(args) > 1 {
				dir = args[1]
			}
			abs, err := dirArg(dir)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			var plan tfjson.Plan
			if err := json.Unmarshal(data, &plan); err != nil {
				return fmt.Errorf("%s is not a plan in JSON (terraform show -json tfplan): %v", args[0], err)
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
			rel, _ := filepath.Rel(top, abs)
			diff, err := exec.CommandContext(ctx, "git", "-C", top, "diff", "-U0", "--no-color", mergeBase, "--", filepath.ToSlash(rel)).Output()
			if err != nil {
				return fmt.Errorf("git diff %s: %v", mergeBase, err)
			}
			changed, dirs := changedLines(string(diff), rel)
			causes := terraform.ExplainPlan(terraform.Analyze(&plan), abs, changed, terraform.ChangedModuleCalls(abs, dirs))
			if asJSON {
				out, _ := json.MarshalIndent(causes, "", "  ")
				fmt.Fprintln(cmd.OutOrStdout(), string(out))
			} else {
				fmt.Fprint(cmd.OutOrStdout(), explainMarkdown(causes))
			}
			if len(causes) > 0 && causes[0].Why == "" {
				return exitError{code: 2}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main", "the change is everything since the merge base with this ref")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the causes as JSON")
	return cmd
}

var (
	diffFileRE = regexp.MustCompile(`^\+\+\+ b/(.+)$`)
	hunkRE     = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)
)

// changedLines reads git diff -U0 output: the changed lines on the new side
// per file relative to the module directory rel (relative to the top of
// the repository), and the directories below it with changed files. A
// deletion marks the lines around it.
func changedLines(diff, rel string) (map[string]map[int]bool, map[string]bool) {
	changed := map[string]map[int]bool{}
	dirs := map[string]bool{}
	prefix := ""
	if rel != "." && rel != "" {
		prefix = filepath.ToSlash(rel) + "/"
	}
	file := ""
	for _, line := range strings.Split(diff, "\n") {
		if m := diffFileRE.FindStringSubmatch(line); m != nil {
			file = ""
			path := m[1]
			if !strings.HasPrefix(path, prefix) {
				continue
			}
			local := strings.TrimPrefix(path, prefix)
			if d := filepath.Dir(filepath.FromSlash(local)); d != "." {
				dirs[d] = true
				continue
			}
			file = local
			continue
		}
		m := hunkRE.FindStringSubmatch(line)
		if m == nil || file == "" {
			continue
		}
		start, _ := strconv.Atoi(m[1])
		count := 1
		if m[2] != "" {
			count, _ = strconv.Atoi(m[2])
		}
		if changed[file] == nil {
			changed[file] = map[int]bool{}
		}
		if count == 0 {
			// Lines were only removed: after line start.
			changed[file][start] = true
			changed[file][start+1] = true
			continue
		}
		for l := start; l < start+count; l++ {
			changed[file][l] = true
		}
	}
	return changed, dirs
}

// explainMarkdown writes the causes for a pull request comment.
func explainMarkdown(causes []terraform.Cause) string {
	total := 0
	for _, c := range causes {
		total += len(c.Changes)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## What causes the plan's %d %s\n\n", total, plural(total, "change", "changes"))
	if total == 0 {
		b.WriteString("The plan changes nothing.\n")
		return b.String()
	}
	for _, c := range causes {
		if c.Why == "" {
			fmt.Fprintf(&b, "**Not explained by this change: %d** (drift, a new provider default or an upstream module version; check these first)\n\n", len(c.Changes))
		} else {
			fmt.Fprintf(&b, "**%s: %d**\n\n", c.Why, len(c.Changes))
		}
		for _, ch := range c.Changes {
			line := fmt.Sprintf("- %s `%s`", ch.Action, ch.Address)
			switch {
			case len(ch.ReplacePaths) > 0:
				line += " (replaced because of " + strings.Join(ch.ReplacePaths, ", ") + ")"
			case len(ch.ChangedKeys) > 0:
				line += " (" + strings.Join(ch.ChangedKeys, ", ") + ")"
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}
