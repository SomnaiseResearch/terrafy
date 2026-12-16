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
	var asJSON, virtual bool
	cmd := &cobra.Command{
		Use:   "explain [plan.json] [dir]",
		Short: "Group a plan's changes by the part of the branch that causes them, the unexplained ones first",
		Long: "Reads a plan (terraform show -json tfplan) and the change since --base, and attributes every change of the plan\n" +
			"to its cause: a resource block the branch changed, a variable or local value it uses (directly, through other\n" +
			"locals, or set in a .tfvars file), the inputs of a module call, or a local module's source. Changes no part of\n" +
			"the branch explains come first: drift, a new provider default or an upstream module version. A reviewer reads\n" +
			"a few causes instead of hundreds of changes.\n\n" +
			"With --virtual no plan is needed: Terrafy plans the branch against --base with mocked providers (a virtual\n" +
			"plan, no credentials or state; see terrafy diff) and explains that.\n\n" +
			"Exit codes: 0 every change is explained, 2 some are not, 1 error.",
		Example: "  terraform plan -out=tfplan && terraform show -json tfplan > plan.json\n  terrafy explain plan.json --base origin/main\n" +
			"  terrafy explain --virtual envs/prod --base origin/main     # no credentials",
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			dir := "."
			var analysis *terraform.Analysis
			note := ""
			switch {
			case virtual:
				if len(args) > 1 {
					return fmt.Errorf("--virtual takes the module directory only")
				}
				if len(args) == 1 {
					dir = args[0]
				}
			case len(args) == 0:
				return fmt.Errorf("name the plan (terraform show -json tfplan > plan.json), or use --virtual to plan without credentials")
			default:
				if len(args) > 1 {
					dir = args[1]
				}
				data, err := os.ReadFile(args[0])
				if err != nil {
					return err
				}
				var plan tfjson.Plan
				if err := json.Unmarshal(data, &plan); err != nil {
					return fmt.Errorf("%s is not a plan in JSON (terraform show -json tfplan): %v", args[0], err)
				}
				analysis = terraform.Analyze(&plan)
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
			rel, _ := filepath.Rel(top, abs)
			if virtual {
				vp, err := virtualPlanFor(cmd, top, mergeBase, rel)
				if err != nil {
					return err
				}
				if vp.Plan == nil {
					fmt.Fprint(cmd.OutOrStdout(), vp.Render())
					return exitError{code: 1}
				}
				analysis = vp.Analysis
				note = "\n<sub>A virtual plan: the base applied with mocked providers, the branch planned against it. Replacements and provider defaults are not modeled.</sub>\n"
			}
			diff, err := exec.CommandContext(ctx, "git", "-C", top, "diff", "-U0", "--no-color", mergeBase, "--", filepath.ToSlash(rel)).Output()
			if err != nil {
				return fmt.Errorf("git diff %s: %v", mergeBase, err)
			}
			changed, dirs := changedLines(string(diff), rel)
			causes := terraform.ExplainPlan(analysis, abs, changed, terraform.ChangedModuleCalls(abs, dirs))
			if asJSON {
				out, _ := json.MarshalIndent(causes, "", "  ")
				fmt.Fprintln(cmd.OutOrStdout(), string(out))
			} else {
				fmt.Fprint(cmd.OutOrStdout(), explainMarkdown(causes)+note)
			}
			if len(causes) > 0 && causes[0].Why == "" {
				return exitError{code: 2}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&base, "base", "origin/main", "the change is everything since the merge base with this ref")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the causes as JSON")
	cmd.Flags().BoolVar(&virtual, "virtual", false, "explain a virtual plan of the branch: no plan file, credentials or state needed")
	return cmd
}

// virtualPlanFor plans the module at rel (relative to the repository's top
// level) against the merge base with mocked providers.
func virtualPlanFor(cmd *cobra.Command, top, mergeBase, rel string) (*terraform.VirtualPlan, error) {
	ctx := cmd.Context()
	e, _, err := engineFor(ctx, filepath.Join(top, rel))
	if err != nil {
		return nil, err
	}
	if e.Runner == nil || e.Runner.Bin == nil {
		return nil, fmt.Errorf("virtual plans need terraform 1.11 or later, which was not found")
	}
	baseRoot, err := os.MkdirTemp("", "terrafy-base-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(baseRoot)
	if err := extractRevision(ctx, top, mergeBase, baseRoot); err != nil {
		return nil, err
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Planning %s against %.7s with mocked providers...\n", filepath.ToSlash(rel), mergeBase)
	return e.Runner.VirtualPlan(ctx, terraform.VirtualPlanOptions{HeadRoot: top, BaseRoot: baseRoot, Module: rel})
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
