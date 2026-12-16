package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/audit"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tftools"
)

func init() { extraCommands = append(extraCommands, newDriftCmd) }

// driftResult is the drift found in one root module.
type driftResult struct {
	Module string             `json:"module"`
	Drift  []terraform.Change `json:"drift"`
	Error  string             `json:"error,omitempty"`
	// ChangedBy names, by address, who changed each object last outside
	// Terraform, from the cloud's audit log.
	ChangedBy map[string]string `json:"changed_by,omitempty"`
	// plan is the refresh-only plan, for the objects' recorded values.
	plan *tfjson.Plan
}

func newDriftCmd() *cobra.Command {
	var jsonOut, issue, who bool
	var from string
	cmd := &cobra.Command{
		Use:   "drift [dir ...]",
		Short: "Find what changed outside Terraform (refresh-only plans) and report it, optionally as a GitHub issue",
		Long: "Runs a refresh-only plan in every root module (or the given directories) and reports each object that changed " +
			"outside Terraform with its risk and what the next apply would do to it. Planning needs read access to the cloud " +
			"account; nothing is changed.\n\nWith --issue the report goes to a GitHub issue labelled drift, which is updated on " +
			"the next run and closed when the drift is gone. Comment @terrafy on it, with the agent workflow, to have Terrafy " +
			"adopt the drift into the code.\n\nFor every drifted object it reads who changed it last outside Terraform from the cloud's " +
			"audit log (AWS CloudTrail, the Azure Activity Log, Google Cloud's audit logs; read-only, through the aws, az and gcloud " +
			"CLIs): the principal, the operation, the time and the client, such as the console. --who=false skips that.\n\n" +
			"Exit code 0: no drift; 2: drift found; 1: an error.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			var results []driftResult
			if from != "" {
				data, err := os.ReadFile(from)
				if err != nil {
					return err
				}
				var p tfjson.Plan
				if err := json.Unmarshal(data, &p); err != nil {
					return fmt.Errorf("%s is not a plan in JSON (terraform show -json): %w", from, err)
				}
				results = append(results, driftResult{Module: from, Drift: terraform.Analyze(&p).Drift, plan: &p})
			} else {
				e, _, err := engineFor(ctx, ".")
				if err != nil {
					return err
				}
				for _, dir := range driftDirs(e, args) {
					results = append(results, planDrift(ctx, e, dir))
				}
			}
			if who {
				for i := range results {
					results[i].ChangedBy = changedBy(ctx, results[i], audit.Changes, cliRun)
				}
			}
			report, count := driftReport(results)
			if jsonOut {
				data, _ := json.MarshalIndent(results, "", "  ")
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
			} else {
				fmt.Fprintln(cmd.OutOrStdout(), report)
			}
			if issue {
				if err := driftIssue(ctx, report, count); err != nil {
					return err
				}
			}
			for _, r := range results {
				if r.Error != "" {
					return exitError{code: 1}
				}
			}
			if count > 0 {
				return exitError{code: 2}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the drift as JSON")
	cmd.Flags().BoolVar(&issue, "issue", false, "open or update a GitHub issue with the report (needs gh), and close it when the drift is gone")
	cmd.Flags().StringVar(&from, "from", "", "read a refresh-only plan in JSON (terraform show -json) instead of planning")
	cmd.Flags().BoolVar(&who, "who", true, "name who changed each object, from the cloud's audit log")
	return cmd
}

// changesFn reads an object's changes from an audit log; audit.Changes in
// production, a fake in tests.
type changesFn func(context.Context, audit.Run, audit.Query) ([]audit.Event, error)

// changedBy asks the audit log of each drifted object's cloud who changed
// it last outside Terraform. Lookups that fail say why, once per cloud.
func changedBy(ctx context.Context, r driftResult, changes changesFn, run audit.Run) map[string]string {
	if r.plan == nil || len(r.Drift) == 0 {
		return nil
	}
	values := map[string]map[string]any{}
	for _, rc := range r.plan.ResourceDrift {
		if rc.Change == nil {
			continue
		}
		if v, ok := rc.Change.Before.(map[string]any); ok {
			values[rc.Address] = v
		}
	}
	out := map[string]string{}
	failed := map[string]string{}
	for _, c := range r.Drift {
		cloud := audit.CloudOf(c.Type)
		if cloud == "" {
			continue
		}
		if msg, ok := failed[cloud]; ok {
			out[c.Address] = msg
			continue
		}
		v := values[c.Address]
		q := audit.Query{Cloud: cloud, Names: audit.NamesFrom(cloud, v)}
		if len(q.Names) == 0 {
			continue
		}
		if arn, ok := v["arn"].(string); ok {
			if parts := strings.Split(arn, ":"); len(parts) > 3 && parts[3] != "" {
				q.Region = parts[3]
			}
		}
		if p, ok := v["project"].(string); ok {
			q.Project = p
		}
		events, err := changes(ctx, run, q)
		switch {
		case err != nil:
			msg := "audit log not readable: " + strings.Join(strings.Fields(err.Error()), " ")
			if len(msg) > 160 {
				msg = msg[:160] + "..."
			}
			failed[cloud] = msg
			out[c.Address] = msg
		case len(events) == 0:
			out[c.Address] = "no change in the audit log's history"
		default:
			if e, ok := audit.LastOutside(events); ok {
				out[c.Address] = e.String()
			} else {
				out[c.Address] = "only Terraform changed it in the audit log's history"
			}
		}
	}
	return out
}

// cliRun runs a read-only cloud CLI command with the user's environment.
func cliRun(ctx context.Context, args []string) ([]byte, error) {
	if _, err := exec.LookPath(args[0]); err != nil {
		return nil, fmt.Errorf("the %s CLI is not installed", args[0])
	}
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, args[0], args[1:]...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return out, nil
}

// driftDirs are the directories to check: the arguments, or every root
// module of the workspace.
func driftDirs(e *tftools.Engine, args []string) []string {
	if len(args) > 0 {
		var out []string
		for _, a := range args {
			abs, _ := filepath.Abs(a)
			out = append(out, abs)
		}
		return out
	}
	var out []string
	for _, m := range e.Workspace().Modules {
		if m.Root {
			out = append(out, m.Dir)
		}
	}
	return out
}

// planDrift runs a refresh-only plan in a root module. The plan file goes
// to a private temporary directory: plans can hold secret values.
func planDrift(ctx context.Context, e *tftools.Engine, dir string) driftResult {
	rel, err := filepath.Rel(e.Root, dir)
	if err != nil || rel == "" {
		rel = dir
	}
	r := driftResult{Module: rel}
	if out, err := e.Runner.Init(ctx, dir, true, false, nil); err != nil || out.ExitCode != 0 {
		r.Error = "terraform init failed: " + firstLines(out, err)
		return r
	}
	tmp, err := os.MkdirTemp("", "terrafy-drift-")
	if err != nil {
		r.Error = err.Error()
		return r
	}
	defer os.RemoveAll(tmp)
	res, err := e.Runner.Plan(ctx, dir, tmp, terraform.PlanOptions{RefreshOnly: true})
	if err != nil {
		r.Error = "the refresh-only plan failed: " + strings.Join(strings.Fields(err.Error()), " ")
		if res != nil && res.Output != "" {
			r.Error += ": " + lastLines(res.Output, 6)
		}
		return r
	}
	r.Drift = res.Analysis.Drift
	r.plan = res.Plan
	return r
}

func firstLines(out *terraform.Output, err error) string {
	if out != nil && strings.TrimSpace(out.Combined()) != "" {
		return lastLines(out.Combined(), 6)
	}
	if err != nil {
		return err.Error()
	}
	return "unknown error"
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " ")
}

// driftReport renders the drift as Markdown and counts the objects.
func driftReport(results []driftResult) (string, int) {
	var b strings.Builder
	count, modules := 0, 0
	for _, r := range results {
		if len(r.Drift) > 0 {
			count += len(r.Drift)
			modules++
		}
	}
	b.WriteString("# Drift\n\n")
	switch count {
	case 0:
		b.WriteString("No object changed outside Terraform.\n")
	default:
		fmt.Fprintf(&b, "%d %s changed outside Terraform in %d %s. The next apply would undo these changes unless the code adopts them.\n",
			count, plural(count, "object", "objects"), modules, plural(modules, "module", "modules"))
	}
	for _, r := range results {
		if len(r.Drift) == 0 && r.Error == "" {
			continue
		}
		fmt.Fprintf(&b, "\n## %s\n\n", r.Module)
		if r.Error != "" {
			fmt.Fprintf(&b, "Could not check: %s\n", r.Error)
			continue
		}
		if len(r.ChangedBy) > 0 {
			b.WriteString("| Object | Change | Risk | What it means | Changed by |\n|---|---|---|---|---|\n")
		} else {
			b.WriteString("| Object | Change | Risk | What it means |\n|---|---|---|---|\n")
		}
		for _, c := range r.Drift {
			change := c.Action
			if c.Action == "update" && len(c.ChangedKeys) > 0 {
				keys := c.ChangedKeys
				if len(keys) > 4 {
					keys = append(keys[:4:4], "...")
				}
				change += " (" + strings.Join(keys, ", ") + ")"
			}
			row := fmt.Sprintf("| `%s` | %s | %s | %s |", c.Address, change, c.Risk, strings.Join(c.Notes, "; "))
			if len(r.ChangedBy) > 0 {
				row += " " + strings.ReplaceAll(r.ChangedBy[c.Address], "|", "/") + " |"
			}
			b.WriteString(row + "\n")
		}
	}
	if count > 0 {
		b.WriteString("\nTo keep a change, adopt it into the code (comment `@terrafy adopt this drift into the code` with the Terrafy " +
			"agent workflow); to undo it, review a plan and apply.\n")
	}
	return b.String(), count
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// driftIssue keeps one open issue labelled drift up to date: opened when
// drift appears, updated while it stays, closed when it is gone.
func driftIssue(ctx context.Context, report string, count int) error {
	gh := func(stdin string, args ...string) (string, error) {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		c := exec.CommandContext(cctx, "gh", args...)
		c.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "NO_COLOR=1")
		if stdin != "" {
			c.Stdin = strings.NewReader(stdin)
		}
		out, err := c.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("gh %s: %s", strings.Join(args[:2], " "), strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	}
	open, err := gh("", "issue", "list", "--label", "drift", "--state", "open", "--json", "number", "--jq", ".[0].number")
	if err != nil {
		return err
	}
	if count == 0 {
		if open != "" {
			_, err := gh("", "issue", "close", open, "--comment", "No drift anymore on "+time.Now().UTC().Format("2006-01-02")+": every object matches the code.")
			return err
		}
		return nil
	}
	title := fmt.Sprintf("Drift: %d %s changed outside Terraform", count, plural(count, "object", "objects"))
	if open != "" {
		if _, err := gh(report, "issue", "edit", open, "--title", title, "--body-file", "-"); err != nil {
			return err
		}
		_, err := gh("", "issue", "comment", open, "--body", "Checked again on "+time.Now().UTC().Format("2006-01-02")+": "+title+".")
		return err
	}
	_, _ = gh("", "label", "create", "drift", "--color", "B60205", "--description", "Changes made outside Terraform", "--force")
	_, err = gh(report, "issue", "create", "--title", title, "--label", "drift", "--body-file", "-")
	return err
}
