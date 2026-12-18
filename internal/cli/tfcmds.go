package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/cost"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/graph"
	"github.com/SomnaiseResearch/terrafy/internal/mcpclient"
	"github.com/SomnaiseResearch/terrafy/internal/mcpserve"
	"github.com/SomnaiseResearch/terrafy/internal/policy"
	"github.com/SomnaiseResearch/terrafy/internal/sandbox"
	"github.com/SomnaiseResearch/terrafy/internal/scan"
	"github.com/SomnaiseResearch/terrafy/internal/skills"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tftools"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func init() {
	extraCommands = append(extraCommands, newScanCmd, newPolicyCmd, newCheckCmd, newPlanCmd, newSchemaCmd, newDocsCmd,
		newMapCmd, newGraphCmd, newSandboxCmd, newSkillsCmd, newMCPCmd, newInitCmd, newImportCmd)
}

// engineFor loads configuration and builds the Terraform engine for dir.
func engineFor(ctx context.Context, dir string) (*tftools.Engine, *tools.Env, error) {
	abs, err := dirArg(dir)
	if err != nil {
		return nil, nil, err
	}
	loaded, err := config.Load(config.Options{Cwd: abs})
	if err != nil {
		return nil, nil, err
	}
	bin, note, berr := terraform.ResolveBinary(ctx, loaded.Config.Terraform.Binary, loaded.Config.Terraform.Install, loaded.ProjectRoot, filepath.Join(loaded.HomeDir, "cache", "terraform"))
	switch {
	case berr != nil && bin != nil:
		fmt.Fprintln(os.Stderr, "Terraform: "+berr.Error())
	case note != "":
		fmt.Fprintln(os.Stderr, note)
	}
	e := tftools.NewEngine(loaded.ProjectRoot, loaded.HomeDir, loaded.Config, bin)
	env := &tools.Env{Root: loaded.ProjectRoot, WorkDir: abs, Files: tools.NewFileTracker(), Checkpoints: tools.NewCheckpoints(), Todos: &tools.TodoList{}, OutputLimit: 1 << 20}
	return e, env, nil
}

// dirArg resolves a directory argument and checks that it is one: a
// mistyped path must be named as such, not show up later as a failing
// terraform, an empty workspace or a configuration file below a file.
func dirArg(dir string) (string, error) {
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(abs)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("no such directory: %s", dir)
	case err != nil:
		return "", err
	case !st.IsDir():
		return "", fmt.Errorf("not a directory: %s", dir)
	}
	return abs, nil
}

func newScanCmd() *cobra.Command {
	var format, minSev, failOn, profile string
	var only []string
	cmd := &cobra.Command{
		Use:   "scan [dir]",
		Short: "Run the policy pack and installed security scanners on a module",
		Long: "Runs the built-in policy pack and the installed scanners (Trivy, Checkov, TFLint, KICS, tfsec, Terrascan) on a\n" +
			"module and merges their findings.\n\n" +
			"Exit code 0: the scan ran and no finding reached --fail-on. Without --fail-on, findings never fail the\n" +
			"command, so pass it in CI (the GitHub action passes --fail-on high). A scanner that fails while others\n" +
			"run is reported as a warning. 2: a finding has at least the --fail-on severity. 1: an error, such as an\n" +
			"invalid flag, a missing directory or no scanner that could run.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			failOnErr := error(nil)
			if failOn != "" {
				failOnErr = oneOf("fail-on", failOn, severities...)
			}
			if err := firstError(
				oneOf("format", format, "text", "json", "sarif"),
				oneOf("min-severity", minSev, severities...),
				failOnErr,
				knownScanners(only),
			); err != nil {
				return err
			}
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			e, env, err := engineFor(ctx, dir)
			if err != nil {
				return err
			}
			if profile != "" {
				e.Cfg.Policy.Profile = profile
			}
			abs, _ := filepath.Abs(dir)
			rep := scan.Run(ctx, abs, e.ScanOptions(only))
			if len(rep.Ran) == 0 {
				// Nothing was checked, which must not read as no findings.
				return noScanner(rep)
			}
			rep.Findings = scan.Filter(rep.Findings, minSev, nil)
			rep.Counts = map[string]int{}
			for _, f := range rep.Findings {
				rep.Counts[f.Severity]++
			}
			switch format {
			case "json":
				data, _ := json.MarshalIndent(rep, "", "  ")
				fmt.Println(string(data))
			case "sarif":
				data, _ := json.MarshalIndent(toSARIF(rep, env.Rel(abs)), "", "  ")
				fmt.Println(string(data))
			default:
				printScan(rep)
			}
			if failOn != "" {
				for _, f := range rep.Findings {
					if scan.AtLeast(f.Severity, failOn) {
						return exitError{code: 2}
					}
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "text", "text, json or sarif")
	cmd.Flags().StringVar(&minSev, "min-severity", "low", "hide findings below: critical, high, medium, low, info")
	cmd.Flags().StringVar(&failOn, "fail-on", "", "exit with code 2 when a finding has at least this severity")
	cmd.Flags().StringVar(&profile, "profile", "", "policy profile: baseline, cis or off")
	cmd.Flags().StringSliceVar(&only, "tools", nil, "only these tools: policy, trivy, checkov, tflint, kics, tfsec, terrascan")
	return cmd
}

// knownScanners rejects a --tools name that no scanner has (compared as
// the scanner selection compares them).
func knownScanners(names []string) error {
	var all []string
	for _, s := range scan.All() {
		all = append(all, s.Name())
	}
	for _, n := range names {
		if !slices.ContainsFunc(all, func(a string) bool { return strings.EqualFold(a, strings.TrimSpace(n)) }) {
			return fmt.Errorf("unknown scanner %q in --tools: use %s", n, orList(all))
		}
	}
	return nil
}

// noScanner explains why a scan ran no scanner at all.
func noScanner(rep *scan.Report) error {
	var why []string
	if len(rep.Missing) > 0 {
		why = append(why, "not installed: "+strings.Join(rep.Missing, ", "))
	}
	failed := make([]string, 0, len(rep.Errors))
	for tool := range rep.Errors {
		failed = append(failed, tool)
	}
	sort.Strings(failed)
	for _, tool := range failed {
		why = append(why, tool+" failed: "+firstLineOf(rep.Errors[tool]))
	}
	if len(why) == 0 {
		why = append(why, "the configuration disables every selected scanner")
	}
	return fmt.Errorf("no scanner could run (%s)", strings.Join(why, "; "))
}

func printScan(rep *scan.Report) {
	t := ui.Current()
	lipgloss.Println(t.Title.Render("Scan") + t.Faint.Render(fmt.Sprintf("  %s  ·  %s", strings.Join(rep.Ran, ", "), rep.Duration.Round(1e8))))
	for tool, e := range rep.Errors {
		lipgloss.Println(t.Fg(t.Warning).Render("  ! "+tool+": ") + firstLineOf(e))
	}
	if len(rep.Findings) == 0 {
		lipgloss.Println(t.Fg(t.Success).Render("  ✓ no findings"))
		return
	}
	for _, f := range rep.Findings {
		loc := f.File
		if f.Line > 0 {
			loc = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		sev := t.Fg(t.Severity(f.Severity)).Bold(true).Render(fmt.Sprintf("%-8s", strings.ToUpper(f.Severity)))
		ids := f.Tool + " " + f.RuleID
		if len(f.Also) > 0 {
			ids += ", " + strings.Join(f.Also, ", ")
		}
		lipgloss.Println("  " + sev + " " + f.Title)
		lipgloss.Println(t.Faint.Render("           " + loc + "  " + f.Resource + "  (" + ids + ")"))
		if f.Resolution != "" {
			lipgloss.Println(t.Faint.Render("           fix: " + firstLineOf(f.Resolution)))
		}
	}
	lipgloss.Println(t.Faint.Render(fmt.Sprintf("\n  %d findings: %d critical, %d high, %d medium, %d low", len(rep.Findings), rep.Counts["critical"], rep.Counts["high"], rep.Counts["medium"], rep.Counts["low"])))
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// toSARIF converts a report to SARIF 2.1.0 for code scanning platforms.
func toSARIF(rep *scan.Report, relDir string) map[string]any {
	level := map[string]string{"critical": "error", "high": "error", "medium": "warning", "low": "note", "info": "note"}
	rules := map[string]map[string]any{}
	var results []map[string]any
	for _, f := range rep.Findings {
		id := f.Tool + "/" + f.RuleID
		if _, ok := rules[id]; !ok {
			r := map[string]any{"id": id, "shortDescription": map[string]string{"text": f.Title}}
			if f.URL != "" {
				r["helpUri"] = f.URL
			}
			rules[id] = r
		}
		uri := filepath.ToSlash(filepath.Join(relDir, f.File))
		loc := map[string]any{"physicalLocation": map[string]any{"artifactLocation": map[string]string{"uri": uri}}}
		if f.Line > 0 {
			loc["physicalLocation"].(map[string]any)["region"] = map[string]int{"startLine": f.Line}
		}
		msg := f.Title
		if f.Resource != "" {
			msg += " (" + f.Resource + ")"
		}
		if f.Resolution != "" {
			msg += ". Fix: " + f.Resolution
		}
		results = append(results, map[string]any{"ruleId": id, "level": level[f.Severity], "message": map[string]string{"text": msg}, "locations": []any{loc}})
	}
	ids := make([]string, 0, len(rules))
	for id := range rules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var ruleList []any
	for _, id := range ids {
		ruleList = append(ruleList, rules[id])
	}
	return map[string]any{
		"version": "2.1.0",
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"runs": []any{map[string]any{
			"tool":    map[string]any{"driver": map[string]any{"name": brand.Name, "version": buildinfo.Version, "informationUri": brand.RepoURL, "rules": ruleList}},
			"results": results,
		}},
	}
}

func newPolicyCmd() *cobra.Command {
	var profile, failOn string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "policy [dir]",
		Short: "Evaluate the Rego policy pack (inspired by the CIS benchmarks) on a module",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// off, which the configuration knows, would run nothing here
			// and report no violations.
			if err := oneOf("profile", profile, "baseline", "cis"); err != nil {
				return err
			}
			if failOn != "" {
				if err := oneOf("fail-on", failOn, severities...); err != nil {
					return err
				}
			}
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			in, err := policy.FromConfig(dir)
			if err != nil {
				return err
			}
			var eng *policy.Engine
			if e, _, err := engineFor(cmd.Context(), dir); err == nil && len(e.PolicyDirs()) > 0 {
				eng, err = policy.New(cmd.Context(), e.PolicyDirs())
				if err != nil {
					return err
				}
			} else if eng, err = policy.Default(cmd.Context()); err != nil {
				return err
			}
			fs, err := eng.Eval(cmd.Context(), in, profile)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				data, _ := json.MarshalIndent(fs, "", "  ")
				fmt.Fprintln(out, string(data))
			} else {
				t := ui.Current()
				n := len(in.Resources)
				lipgloss.Fprintln(out, t.Title.Render("Policy")+t.Faint.Render(fmt.Sprintf("  profile %s  ·  %d %s", profile, n, plural(n, "resource", "resources"))))
				for _, f := range fs {
					sev := t.Fg(t.Severity(f.Severity)).Bold(true).Render(fmt.Sprintf("%-8s", strings.ToUpper(f.Severity)))
					lipgloss.Fprintln(out, "  "+sev+" "+f.ID+"  "+f.Title)
					lipgloss.Fprintln(out, t.Faint.Render(fmt.Sprintf("           %s:%d  %s", f.File, f.Line, f.Address)))
				}
				if len(fs) == 0 {
					lipgloss.Fprintln(out, t.Fg(t.Success).Render("  ✓ no policy violations"))
				}
			}
			if failOn != "" {
				for _, f := range fs {
					if scan.AtLeast(f.Severity, failOn) {
						return exitError{code: 2}
					}
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "cis", "baseline or cis")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	cmd.Flags().StringVar(&failOn, "fail-on", "", "exit with code 2 when a finding has at least this severity")
	return cmd
}

func newCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check [dir]",
		Short: "Run the full quality gate on a module (schema, validate, lint, policies, scanners)",
		Long: "Runs the quality gate on a module, as the agent does before it answers: provider schema, terraform validate,\n" +
			"an offline plan with mocked providers, objects the change would destroy, structure, the policy pack and the\n" +
			"installed scanners.\n\n" +
			"Exit code 0: the gate passed; notes and suggestions do not fail it. 2: something must be fixed, including\n" +
			"an existing object the change would destroy or replace (compared with a local terraform.tfstate or the\n" +
			"last commit). 1: an error, such as a directory without Terraform files.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			e, env, err := engineFor(cmd.Context(), dir)
			if err != nil {
				return err
			}
			abs, _ := filepath.Abs(dir)
			// Nothing to check is not a passed check.
			if m, err := terraform.ScanModule(abs); err != nil || len(m.Files) == 0 {
				return fmt.Errorf("no Terraform files in %s", dir)
			}
			g := &tftools.Gate{E: e, Env: env}
			t := ui.Current()
			text, ok := g.CheckModule(cmd.Context(), abs, nil, func(ev agent.Event) {
				if ev.Kind != agent.EvGate || ev.GateStatus == "running" || ev.GateStage == "done" {
					return
				}
				mark := map[string]string{"pass": t.Fg(t.Success).Render("✓"), "fail": t.Fg(t.Error).Render("✗"), "skip": t.Faint.Render("–"), "note": t.Fg(t.Warning).Render("•")}[ev.GateStatus]
				lipgloss.Println("  " + mark + " " + ev.GateStage + t.Faint.Render("  "+ev.Text))
			})
			fmt.Fprint(cmd.OutOrStdout(), tftools.UserReport(text))
			if !ok {
				return exitError{code: 2}
			}
			lipgloss.Println(t.Fg(t.Success).Render("  ✓ quality gate passed"))
			return nil
		},
	}
}

func newPlanCmd() *cobra.Command {
	var from string
	var asJSON bool
	var targets, excludes []string
	cmd := &cobra.Command{
		Use:   "plan [dir]",
		Short: "Plan a module and show its blast radius (or analyze an existing plan with --from)",
		Long: "Plans a module with the user's credentials (read-only) and shows the blast radius: counts per action, every change\n" +
			"ranked by risk, replacement reasons, drift and moved block hints.\n\n" +
			"Credentials come from wherever Terraform finds them: the environment, a profile, or an instance or workload\n" +
			"role. When the plan fails for lack of valid credentials, it plans offline against the module's terraform.tfstate\n" +
			"instead, without refreshing, so changes made outside Terraform stay invisible. That needs a non-empty\n" +
			"terraform.tfstate in the module directory with the local backend, AWS as the only cloud provider, and no data\n" +
			"source that calls the cloud's API. Without credentials and such a state, terrafy diff (a virtual plan against a\n" +
			"git base) and terrafy check (the quality gate, with an offline plan against mocked providers) still work.\n\n" +
			"--exclude leaves resources or modules out (globs allowed): everything else is planned with -target, except what\n" +
			"depends on an excluded resource (Terraform's dependency graph says what), which is listed. --target takes globs too.",
		Example: "  terrafy plan envs/prod\n" +
			"  terrafy plan envs/prod --exclude module.legacy --exclude 'aws_instance.*'\n" +
			"  terrafy plan --target 'module.*.aws_s3_bucket.logs'",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var analysis *terraform.Analysis
			planJSON := ""
			if from != "" {
				p, err := terraform.ReadPlanJSON(from)
				if err != nil {
					return err
				}
				analysis = terraform.Analyze(p)
				planJSON = from
			} else {
				dir := "."
				if len(args) > 0 {
					dir = args[0]
				}
				e, _, err := engineFor(cmd.Context(), dir)
				if err != nil {
					return err
				}
				if e.Runner.Bin == nil {
					return terraform.ErrNotFound
				}
				abs, _ := filepath.Abs(dir)
				opts := terraform.PlanOptions{OnOutput: func(s string) { fmt.Fprint(os.Stderr, s) }}
				if m, merr := terraform.ScanModule(abs); merr == nil && !m.Initialized {
					if out, ierr := e.Runner.Init(cmd.Context(), abs, true, false, opts.OnOutput); ierr != nil || out.ExitCode != 0 {
						if ierr == nil {
							ierr = out.Err()
						}
						return fmt.Errorf("init: %w", ierr)
					}
				}
				// An older state put back, or one from another history,
				// turns a plan into a destroy: say so before anything else.
				for _, w := range e.StateWarnings(abs) {
					fmt.Fprintln(os.Stderr, "STATE WARNING: "+w)
				}
				opts.Targets = targets
				if terraform.NeedsTargeting(targets, excludes) {
					tg, err := e.Runner.ExpandTargets(cmd.Context(), abs, targets, excludes, nil)
					if err != nil {
						return err
					}
					opts.Targets = tg.Targets
					fmt.Fprintln(os.Stderr, tg.Summary())
				}
				res, err := e.Runner.Plan(cmd.Context(), abs, filepath.Join(e.Home, "plans", "cli"), opts)
				if err == nil {
					e.RecordState(abs)
				}
				if err != nil && tftools.IsCredentialError(err.Error()) {
					// No usable credentials: compare with a local state file
					// offline. The plan above ran first because credentials
					// can come from roles that no setting names.
					off, why := offlinePlan(cmd.Context(), e, abs, opts)
					if off == nil {
						return noCredentials(dir, why)
					}
					fmt.Fprintln(os.Stderr, "No cloud credentials: planned offline against terraform.tfstate without refreshing (changes made outside Terraform are not visible).")
					res, err = off, nil
				}
				if err != nil {
					if res != nil {
						// Terraform's output, with its error, is on the
						// screen already.
						return errors.New("terraform plan failed (its output is above)")
					}
					return err
				}
				analysis = res.Analysis
				if res.PlanFile != "" {
					planJSON = filepath.Join(filepath.Dir(res.PlanFile), "terrafy.tfplan.json")
				}
			}
			if asJSON {
				data, _ := json.MarshalIndent(analysis, "", "  ")
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return nil
			}
			fmt.Print(analysis.Summary())
			if planJSON != "" && cost.Available() {
				if loaded, err := config.Load(config.Options{Cwd: "."}); err != nil || loaded.Config.Cost.Infracost != "off" {
					if est, err := cost.FromPlan(cmd.Context(), planJSON); err == nil {
						fmt.Println(est.Summary())
					} else {
						fmt.Fprintln(os.Stderr, "Cost: "+err.Error())
					}
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "analyze this plan JSON (terraform show -json tfplan) instead of planning")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the analysis as JSON")
	cmd.Flags().StringArrayVar(&targets, "target", nil, "plan only this resource or module (globs allowed; repeatable)")
	cmd.Flags().StringArrayVar(&excludes, "exclude", nil, "leave this resource or module out, with what depends on it (globs allowed; repeatable)")
	return cmd
}

// offlinePlan plans the module in abs against its local terraform.tfstate
// without credentials. Without a result, why says what prevented it.
func offlinePlan(ctx context.Context, e *tftools.Engine, abs string, opts terraform.PlanOptions) (res *terraform.PlanResult, why string) {
	if _, ok := terraform.LocalState(abs); !ok {
		return nil, "there is no local terraform.tfstate to plan offline against"
	}
	m, err := terraform.ScanModule(abs)
	if err != nil {
		return nil, "the offline plan could not read the module: " + firstLineOf(err.Error())
	}
	res, err = e.Runner.OfflineStatePlan(ctx, e.Root, abs, filepath.Join(e.Home, "plans", "cli-offline"), m, opts)
	switch {
	case err == nil:
		return res, ""
	case res != nil:
		return nil, "the offline plan against terraform.tfstate failed too (its output is above)"
	}
	return nil, "the offline plan against terraform.tfstate is not possible: " + firstLineOf(err.Error())
}

// noCredentials explains, once, a plan that could not authenticate and
// could not plan offline either: Terraform's own error is on the screen
// already. It names the checks that need no credentials.
func noCredentials(dir, why string) error {
	if dir == "" {
		dir = "."
	}
	diff, check := "terrafy diff "+dir+" --base origin/main", "terrafy check "+dir
	w := max(len(diff), len(check))
	return fmt.Errorf("terraform plan could not authenticate with the cloud (Terraform's error is above), and %s.\n"+
		"Give it credentials (environment variables, a profile, or an instance or workload role), or check the change without them:\n"+
		"  %-*s  what the change does, planned against the base branch with mocked providers\n"+
		"  %-*s  the quality gate, with an offline plan against mocked providers", why, w, diff, w, check)
}

// runToolOnce runs an agent tool for a command and prints its result;
// forPeople, when set, rewrites what the tool says to the agent.
func runToolOnce(cmd *cobra.Command, dir string, tool tools.Tool, input map[string]any, forPeople func(string) string) error {
	ctx := cmd.Context()
	_, env, err := engineFor(ctx, dir)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(input)
	res := tool.Run(ctx, env, raw)
	text := res.Content
	if forPeople != nil {
		text = forPeople(text)
	}
	fmt.Fprintln(cmd.OutOrStdout(), text)
	if res.IsError {
		return exitError{code: 1}
	}
	return nil
}

func newSchemaCmd() *cobra.Command {
	var kind, provider, version, dir string
	var computed bool
	cmd := &cobra.Command{
		Use:   "schema <type>",
		Short: "Show the exact schema of a resource, data source or provider for the locked provider version",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := oneOf("kind", kind, "resource", "data", "ephemeral", "provider"); err != nil {
				return err
			}
			e, _, err := engineFor(cmd.Context(), dir)
			if err != nil {
				return err
			}
			return runToolOnce(cmd, dir, tftools.SchemaTool{E: e}, map[string]any{"type": args[0], "kind": kind, "provider": provider, "version": version, "dir": dir, "computed": computed}, tftools.UserSchema)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "resource", "resource, data, ephemeral or provider")
	cmd.Flags().StringVar(&provider, "provider", "", "provider source, e.g. hashicorp/aws")
	cmd.Flags().StringVar(&version, "version", "", "provider version constraint")
	cmd.Flags().StringVar(&dir, "dir", ".", "module whose locked version to use")
	cmd.Flags().BoolVar(&computed, "computed", false, "include read-only attributes")
	return cmd
}

func newDocsCmd() *cobra.Command {
	var kind, provider, version, section string
	cmd := &cobra.Command{
		Use:   "docs <type>",
		Short: "Show registry documentation for a resource, data source, function or guide",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := oneOf("section", section, "all", "example", "arguments", "attributes", "import"); err != nil {
				return err
			}
			e, _, err := engineFor(cmd.Context(), ".")
			if err != nil {
				return err
			}
			return runToolOnce(cmd, ".", tftools.DocsTool{E: e}, map[string]any{"type": args[0], "kind": kind, "provider": provider, "version": version, "section": section}, nil)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "resource", "resource, data, ephemeral, function or guide")
	cmd.Flags().StringVar(&provider, "provider", "", "provider source")
	cmd.Flags().StringVar(&version, "version", "", "exact provider version")
	cmd.Flags().StringVar(&section, "section", "all", "all, example, arguments, attributes or import")
	return cmd
}

func newMapCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "map [dir]",
		Short: "Show the Terraform workspace: modules, providers, resources, variables, outputs",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			e, _, err := engineFor(cmd.Context(), dir)
			if err != nil {
				return err
			}
			fmt.Print(e.Workspace().Map(0))
			return nil
		},
	}
}

func newSandboxCmd() *cobra.Command {
	var engine string
	cmd := &cobra.Command{
		Use:   "sandbox [status|up|down]",
		Short: "Manage the local AWS emulator used for sandbox applies",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			op := "status"
			if len(args) > 0 {
				op = args[0]
			}
			if !slices.Contains([]string{"status", "up", "start", "down", "stop"}, op) {
				return fmt.Errorf("unknown operation %q: use status, up or down", op)
			}
			eng, err := sandbox.Resolve(engine)
			if err != nil {
				return err
			}
			t := ui.Current()
			switch op {
			case "up", "start":
				var inst *sandbox.Instance
				err := sandbox.Exclusive(cmd.Context(), eng.Name, func() error {
					var err error
					inst, err = sandbox.Start(cmd.Context(), eng, func(s string) { lipgloss.Println(t.Faint.Render("  · " + s)) })
					return err
				})
				if err != nil {
					return err
				}
				lipgloss.Println(t.Fg(t.Success).Render("  ✓ "+eng.Name+" running at "+inst.Endpoint) + t.Faint.Render("  account "+eng.Account))
				fmt.Println("\n  To use it from a shell:")
				for _, kv := range inst.Env() {
					if strings.HasPrefix(kv, "AWS_") {
						fmt.Println("  export " + kv)
					}
				}
			case "down", "stop":
				if err := sandbox.Exclusive(cmd.Context(), eng.Name, func() error { return sandbox.Stop(cmd.Context(), eng) }); err != nil {
					return err
				}
				lipgloss.Println(t.Fg(t.Success).Render("  ✓ " + eng.Name + " stopped"))
			default:
				for _, n := range sandbox.EngineNames {
					e := sandbox.Engines[n]
					state := t.Faint.Render("stopped")
					if inst, ok := sandbox.Status(cmd.Context(), e); ok {
						state = t.Fg(t.Success).Render("running at " + inst.Endpoint)
					}
					lipgloss.Println(fmt.Sprintf("  %-13s %s", n, state) + t.Faint.Render("  "+e.Notes))
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&engine, "engine", "auto", "aws-emulator, floci, moto or localstack")
	return cmd
}

func newSkillsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "skills [name]",
		Short: "List skills or print one",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			root := config.ProjectRoot(cwd)
			list, warnings := skills.Load(config.HomeDir(), root, config.IsTrusted(config.HomeDir(), root))
			t := ui.Current()
			if len(args) == 1 {
				for _, s := range list {
					if s.Name == args[0] {
						fmt.Println(s.Body)
						return nil
					}
				}
				return fmt.Errorf("no skill %q", args[0])
			}
			for _, s := range list {
				lipgloss.Println(t.Fg(t.Primary).Render(fmt.Sprintf("  %-26s", s.Name)) + t.Faint.Render(" "+s.Source+"  ") + s.Description)
			}
			for _, w := range warnings {
				lipgloss.Println(t.Fg(t.Warning).Render("  ! " + w))
			}
			return nil
		},
	}
}

func newMCPCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Connect to the configured MCP servers and list their tools",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, _ := os.Getwd()
			loaded, err := config.Load(config.Options{Cwd: cwd})
			if err != nil {
				return err
			}
			t := ui.Current()
			if len(loaded.Config.MCPServers) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No MCP servers configured. Add one to "+config.UserConfigHint()+", for example:\n\n[mcp_servers.terraform]\ncommand = \"docker\"\nargs = [\"run\", \"-i\", \"--rm\", \"hashicorp/terraform-mcp-server\"]")
				return nil
			}
			m := mcpclient.Connect(cmd.Context(), loaded.Config.MCPServers)
			defer m.Close()
			for _, s := range m.Servers {
				if s.Err != nil {
					lipgloss.Println(t.Fg(t.Error).Render("  ✗ "+s.Name+": ") + s.Err.Error())
					continue
				}
				lipgloss.Println(t.Fg(t.Success).Render("  ✓ "+s.Name) + t.Faint.Render(fmt.Sprintf("  %d tools", len(s.Tools))))
				for _, tl := range s.Tools {
					lipgloss.Println(t.Faint.Render("      " + mcpclient.ToolName(s.Name, tl.Name)))
				}
			}
			return nil
		},
	}
	cmd.AddCommand(newMCPServeCmd())
	return cmd
}

func newGraphCmd() *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:   "graph [dir]",
		Short: "Show the resources of a module as a dependency tree (or as a Mermaid flowchart)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := oneOf("format", format, "tree", "mermaid"); err != nil {
				return err
			}
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			g, err := graph.Build(dir)
			if err != nil {
				return err
			}
			if format == "mermaid" {
				fmt.Print(graph.Mermaid(g))
				return nil
			}
			lipgloss.Println(graph.Render(g, terminalWidth()))
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "tree", "tree or mermaid (a flowchart GitHub renders in Markdown)")
	return cmd
}

func newInitCmd() *cobra.Command {
	var model string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Write AGENTS.md, the project guide for coding agents, from the facts of this workspace",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			e, _, err := engineFor(cmd.Context(), ".")
			if err != nil {
				return err
			}
			file := tftools.GuideFile(e.Root)
			f := &rootFlags{outputFormat: "text", mode: "accept-edits", model: model}
			return runHeadless(cmd.Context(), f, e.InitPrompt(file))
		},
	}
	cmd.Flags().StringVarP(&model, "model", "m", "", "model as provider/model")
	return cmd
}

func newImportCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "import", Short: "Bring existing cloud objects under Terraform"}
	var types []string
	var cloud, resourceGroup, subscription, project, match, region, out string
	var inSandbox bool
	discover := &cobra.Command{
		Use:   "discover [dir]",
		Short: "List existing cloud objects (AWS by type, an Azure resource group, a Google Cloud project; read-only) and write import blocks for them",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}

			var re *regexp.Regexp
			if match != "" {
				var err error
				if re, err = regexp.Compile(match); err != nil {
					return fmt.Errorf("--match: %w", err)
				}
			}
			env := os.Environ()
			if inSandbox {
				eng, err := sandbox.Resolve("auto")
				if err != nil {
					return err
				}
				inst, ok := sandbox.Status(cmd.Context(), eng)
				if !ok {
					return fmt.Errorf("the %s sandbox is not running; start it with terrafy sandbox up", eng.Name)
				}
				env = inst.Env()
			} else if region != "" {
				env = append(env, "AWS_REGION="+region, "AWS_DEFAULT_REGION="+region)
			}
			var targets []tftools.ImportTarget
			switch cloud {
			case "aws":
				if len(types) == 0 {
					return fmt.Errorf("--types is required for AWS (supported: %s)", strings.Join(tftools.AWSImportableTypes(), ", "))
				}
				var err error
				if targets, err = tftools.DiscoverAWS(cmd.Context(), env, types, re); err != nil {
					return err
				}
			case "azure":
				if resourceGroup == "" {
					return fmt.Errorf("--resource-group is required for Azure")
				}
				found, skipped, err := tftools.DiscoverAzure(cmd.Context(), os.Environ(), subscription, resourceGroup, types, re)
				if err != nil {
					return err
				}
				targets = found
				for typ, n := range skipped {
					fmt.Fprintf(os.Stderr, "not mapped, import by hand: %s (%d)\n", typ, n)
				}
			case "gcp", "google":
				if project == "" {
					return fmt.Errorf("--project is required for Google Cloud")
				}
				found, skipped, err := tftools.DiscoverGCP(cmd.Context(), os.Environ(), project, types, re)
				if err != nil {
					return err
				}
				targets = found
				for typ, n := range skipped {
					fmt.Fprintf(os.Stderr, "not mapped, import by hand: %s (%d)\n", typ, n)
				}
			default:
				return fmt.Errorf("--cloud must be aws, azure or gcp")
			}
			declared := map[string]bool{}
			if m, err := terraform.ScanModule(dir); err == nil {
				for _, r := range m.Resources {
					declared[r.Type+"."+r.Name] = true
				}
			}
			blocks, n := tftools.ImportBlocks(targets, declared)
			if n == 0 {
				fmt.Fprintln(os.Stderr, "Nothing found to import.")
				return nil
			}
			if out == "" {
				fmt.Print(blocks)
				fmt.Fprintf(os.Stderr, "%d import block(s). Next: save them, run terraform plan -generate-config-out=generated.tf, and clean the generated code.\n", n)
				return nil
			}
			path := filepath.Join(dir, out)
			if _, err := os.Stat(path); err == nil {
				return fmt.Errorf("%s exists; choose another --out", path)
			}
			if err := os.WriteFile(path, []byte(blocks), 0o644); err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "Wrote %d import block(s) to %s. Next: terraform plan -generate-config-out=generated.tf, then clean the generated code.\n", n, path)
			return nil
		},
	}
	discover.Flags().StringVar(&cloud, "cloud", "aws", "aws, azure or gcp")
	discover.Flags().StringSliceVar(&types, "types", nil, "Terraform resource types, e.g. aws_s3_bucket,aws_dynamodb_table (required for AWS, a filter for Azure)")
	discover.Flags().StringVar(&resourceGroup, "resource-group", "", "Azure: the resource group to import")
	discover.Flags().StringVar(&subscription, "subscription", "", "Azure: subscription (default: the CLI's)")
	discover.Flags().StringVar(&project, "project", "", "Google Cloud: the project id")
	discover.Flags().StringVar(&match, "match", "", "only objects whose import id matches this regular expression")
	discover.Flags().StringVar(&region, "region", "", "AWS region (default: the CLI's)")
	discover.Flags().StringVar(&out, "out", "", "write the blocks to this file in the module instead of printing them")
	discover.Flags().BoolVar(&inSandbox, "sandbox", false, "AWS: discover in the running local AWS emulator instead of the real account")
	cmd.AddCommand(discover)
	return cmd
}

func newMCPServeCmd() *cobra.Command {
	var sandbox, cloud bool
	cmd := &cobra.Command{
		Use:   "serve [dir]",
		Short: "Offer Terrafy's Terraform tools to another agent over MCP (stdio)",
		Long: "Runs an MCP server on standard input and output that offers Terrafy's checks to another coding agent: the exact " +
			"provider schema, registry documentation, validate, the quality gate, offline plans with a blast radius, the policy " +
			"pack and IAM action names. Real applies, state changes and terraform test are never offered.\n\n" +
			"Claude Code:  claude mcp add terrafy -- terrafy mcp serve\n" +
			"Cursor:       {\"mcpServers\": {\"terrafy\": {\"command\": \"terrafy\", \"args\": [\"mcp\", \"serve\"]}}}\n" +
			"Codex:        [mcp_servers.terrafy] command = \"terrafy\", args = [\"mcp\", \"serve\"]",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			e, env, err := engineFor(cmd.Context(), dir)
			if err != nil {
				return err
			}
			env.OutputLimit = 200_000
			s := mcpserve.NewServer(mcpserve.Tools(e, env, mcpserve.Options{Sandbox: sandbox, Cloud: cloud}), env)
			return s.Run(cmd.Context(), &mcp.StdioTransport{})
		},
	}
	cmd.Flags().BoolVar(&sandbox, "sandbox", false, "also offer deployments to the local AWS emulator (needs Docker)")
	cmd.Flags().BoolVar(&cloud, "cloud", false, "also offer read-only lookups in your cloud accounts and import discovery")
	return cmd
}
