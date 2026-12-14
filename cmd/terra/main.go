package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/agent"
	"github.com/SomnaiseResearch/terra/internal/bundle"
	"github.com/SomnaiseResearch/terra/internal/policy"
	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/SomnaiseResearch/terra/internal/scan"
	"github.com/SomnaiseResearch/terra/internal/tf"
	"github.com/SomnaiseResearch/terra/internal/tools"
	"github.com/SomnaiseResearch/terra/internal/ui"
	"golang.org/x/term"
)

const version = "0.1.0"
const usage = `Terra · Terraform coding agent

Usage
  terra [-C DIR]                        Start a conversation
  terra [-C DIR] -edit "TASK"           Require and print a real patch, never save
  terra [-C DIR] -p "TASK"              One read-only run with a proposed diff
  terra [-C DIR] run "COMMAND"          Run a command in a copy of visible sources
  terra [-C DIR] inspect                Show HCL map and locked providers
  terra [-C DIR] [-json] check          Audit HCL without a model
  terra [-C DIR] review all|test|SCANNER    Run security scanners or plan-only tests
  terra [-C DIR] verify [fresh]         Check the proposal, optionally initialize a copy
  terra [-C DIR] draft PROVIDER TYPE NAME  Generate HCL from a local schema
  terra [-C DIR] rename TYPE.OLD NEW    Preview a resource migration
  terra [-C DIR] schema PROVIDER TYPE   Inspect installed schema
  terra [-C DIR] docs PROVIDER TYPE [VERSION]
  terra controls TYPE                   List security criteria for a resource
  terra [-json] policy [FILE.json|-]     Run embedded controls on a JSON plan
  terra plan [FILE.json|-]              Read terraform show -json output
  terra cloud aws|azure|gcp             Read current CLI identity or project
  terra web QUERY                       Search the web via Brave
  terra integrity                       Verify bundled tools and assets
  terra doctor                          Show available tools and model status

Use hashicorp/aws and aws_s3_bucket, or prefix a data source with data.
Check and inspect are local. Verify and schema can run provider plugins.
Options must precede the command.`

var findings = errors.New("blocking Terraform findings")

type app struct {
	*ui.Console
	session     *agent.Session
	interactive bool
	asJSON      bool
}

func main() {
	if err := run(); err != nil {
		if errors.Is(err, findings) {
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "terra:", tools.Clean(err.Error()))
		os.Exit(1)
	}
}
func run() error {
	dir := flag.String("C", ".", "project directory or Terraform root module")
	edit := flag.String("edit", "", "return a unified diff on stdout or fail")
	verify := flag.Bool("allow-verify", false, "allow Terraform plugins for headless validation")
	task := flag.String("p", "", "run a single prompt")
	asJSON := flag.Bool("json", false, "machine-readable check and scanner output")
	showVersion := flag.Bool("version", false, "print version")
	provider := flag.String("provider", "", "model backend: deepseek, openai, anthropic or compatible")
	model := flag.String("model", "", "override the model name")
	budget := flag.Int("steps", 24, "maximum model calls per request")
	flag.Usage = func() { fmt.Fprintln(flag.CommandLine.Output(), usage); flag.PrintDefaults() }
	flag.Parse()
	if *showVersion {
		fmt.Println("terra " + version)
		return nil
	}
	if *budget < 1 || *budget > 100 {
		return errors.New("choose 1–100 model calls")
	}
	if *edit != "" {
		if *task != "" {
			return errors.New("choose -edit or -p")
		}
		*task = *edit
	}
	if *task != "" && flag.NArg() != 0 {
		return errors.New("use either -p or a subcommand")
	}
	interactive := flag.NArg() == 0 && *task == ""
	if interactive && (!term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd()))) {
		fmt.Println(usage)
		return nil
	}
	if err := bundle.Activate(); err != nil {
		return err
	}
	c := ui.New(interactive)
	p, err := project.Open(*dir)
	if err != nil {
		return err
	}
	defer p.Root.Close()
	cfg := agent.FromEnv()
	if *provider != "" {
		cfg = agent.ForProvider(*provider)
	}
	if *model != "" {
		cfg.Model = *model
	}
	kit := &tools.Kit{Project: p, Log: c.Log, Approve: c.Confirm}
	s := &agent.Session{Config: cfg, Kit: kit, MaxSteps: *budget, Progress: c.Step}
	a := &app{c, s, interactive, *asJSON}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *task != "" {
		s.Headless = true
		s.AllowVerify = *verify
		if *verify {
			kit.Approve = func(action, detail string) bool { return action == "Verify proposed Terraform" }
		}
		if *edit != "" {
			answer, err := s.Edit(ctx, *task)
			if err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, answer)
			fmt.Fprintln(os.Stderr, "Preview only · "+kit.Verdict)
			if *verify && p.HasTerraformChanges() && kit.Verdict != "Root validated" {
				return errors.New("no verified patch available")
			}
			patch := kit.SafeDiff()
			if patch != p.Diff() || tools.Clean(patch) != patch {
				return errors.New("unsafe patch for stdout. Review interactively")
			}
			fmt.Print(patch)
			return nil
		}
		answer, err := s.Run(ctx, *task)
		if err != nil {
			return err
		}
		c.Line(answer)
		if len(p.Pending) > 0 {
			fmt.Fprintln(os.Stderr, tools.Clean(tf.Redact(kit.SafeDiff())))
		}
		return nil
	}
	if !interactive {
		return a.command(ctx, flag.Args())
	}
	c.Banner(s, version)
	for {
		line, err := c.Prompt(s)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if errors.Is(err, io.EOF) || line == "/exit" || line == "/quit" {
			if len(p.Pending) > 0 && !c.Confirm("Discard unsaved changes and exit?", strings.Join(p.Names(), ", ")) {
				continue
			}
			return nil
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "/edit ") {
			var answer string
			answer, err = s.Edit(ctx, strings.TrimSpace(strings.TrimPrefix(line, "/edit ")))
			if err == nil {
				c.Line(answer)
				c.Diff(p.Diff())
			}
		} else if strings.HasPrefix(line, "/run ") {
			err = a.command(ctx, []string{"run", strings.TrimPrefix(line, "/run ")})
		} else if strings.HasPrefix(line, "/") {
			err = a.command(ctx, strings.Fields(strings.TrimPrefix(line, "/")))
		} else {
			var answer string
			answer, err = s.Run(ctx, line)
			if err == nil {
				c.Line("\n" + answer)
			}
			if len(p.Pending) > 0 {
				c.Line("\n  Review with /diff, then /save or /discard.")
			}
		}
		if err != nil && !errors.Is(err, findings) {
			c.Fail(err)
		}
		if ctx.Err() != nil {
			stop()
			ctx, stop = signal.NotifyContext(context.Background(), os.Interrupt)
		}
	}
}

func (a *app) command(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("try /help")
	}
	k := a.session.Kit
	p := k.Project
	cmd, args := args[0], args[1:]
	printResult := func(s string, err error) error {
		if err == nil {
			a.Line(s)
		}
		return err
	}
	switch cmd {
	case "help":
		if a.interactive {
			a.Help()
		} else {
			a.Line(usage)
		}
	case "integrity":
		return printResult(bundle.Check())
	case "run":
		if len(args) != 1 {
			return errors.New("supply one quoted command, e.g. terra run \"go test ./...\"")
		}
		if a.interactive && !a.Confirm("Run on host in a temporary source copy with your permissions?", args[0]+"\n"+k.SafeDiff()) {
			return nil
		}
		output, err := k.Command(ctx, args[0], true)
		if len(output) != 0 {
			a.Line(string(output))
		}
		return err
	case "doctor":
		a.Line("Root    " + p.Root.Name())
		if err := a.session.Config.Ready(); err != nil {
			a.Line("Model   " + err.Error())
		} else {
			a.Line("Model   " + a.session.Config.Model + " (configured)")
		}
		for _, tool := range append([]string{"terraform", "git", "aws", "az", "gcloud"}, scan.Names...) {
			path, err := exec.LookPath(tool)
			if err != nil {
				path = "—"
			}
			a.Line(fmt.Sprintf("%-10s %s", tool, path))
		}
		if os.Getenv("BRAVE_API_KEY") == "" {
			a.Line("Search    set BRAVE_API_KEY")
		} else {
			a.Line("Search    Brave configured")
		}
	case "model":
		if len(args) == 0 {
			a.Line(a.session.Config.Model)
			return nil
		}
		if len(args) > 2 {
			return errors.New("usage: model PROVIDER [MODEL]")
		}
		next := agent.ForProvider(args[0])
		if len(args) == 2 {
			next.Model = args[1]
		}
		if err := next.Ready(); err != nil {
			return err
		}
		if len(p.Pending) > 0 && !a.Confirm("Switch model with a pending proposal?", "The new model can receive source and pending changes.") {
			return nil
		}
		a.session.Clear()
		a.session.Config = next
		a.Notice("Switched to " + next.Model + ". Conversation history cleared.")
	case "status":
		a.Line(a.session.Status())
	case "clear":
		a.session.Clear()
		a.Notice("Conversation cleared. Pending edits kept.")
	case "impact":
		return printResult(tf.Impact(p))
	case "diff":
		a.Diff(p.Diff())
	case "discard":
		if a.Confirm("Discard all pending edits?", strings.Join(p.Names(), ", ")) {
			clear(p.Pending)
			k.Verdict = ""
			a.Notice("Proposal discarded.")
		}
	case "save":
		if len(p.Pending) == 0 {
			return errors.New("no changes to save")
		}
		a.Diff(p.Diff())
		if impact, err := tf.Impact(p); err == nil {
			a.Line(impact)
		} else {
			a.Fail(err)
		}
		if a.Confirm("Write the reviewed files to disk?", k.Verdict+" · "+strings.Join(p.Names(), ", ")) {
			if err := p.Save(); err != nil {
				return err
			}
			a.Notice("Files saved. No infrastructure changes were applied.")
			k.Verdict = ""
		}
	case "inspect", "check":
		index, fs, err := tf.Inspect(p)
		if err != nil {
			return err
		}
		if cmd == "inspect" {
			a.Line(index)
			return nil
		}
		if a.asJSON {
			if fs == nil {
				fs = []tf.Finding{}
			}
			if err := json.NewEncoder(os.Stdout).Encode(fs); err != nil {
				return err
			}
		} else {
			a.Line(tools.Report(fs))
		}
		for _, f := range fs {
			if f.Severity == "high" || f.Severity == "error" {
				return findings
			}
		}
	case "rename":
		if len(args) != 2 {
			return errors.New("usage: rename TYPE.OLD NEW")
		}
		msg, err := k.Edit("rename_resource", map[string]string{"from": args[0], "new": args[1]})
		if err != nil {
			return err
		}
		if a.interactive {
			a.Line(msg)
		} else {
			fmt.Fprintln(os.Stderr, "Preview only. No files written.")
		}
		a.Diff(p.Diff())
	case "review":
		if len(args) != 1 {
			return errors.New("usage: review all|test|tflint|trivy|checkov|tfsec|terrascan|kics|gitleaks|conftest")
		}
		if args[0] == "test" {
			return printResult(tf.Test(ctx, p))
		}
		reports, err := scan.Run(ctx, p, args[0])
		if err != nil {
			return err
		}
		if a.asJSON {
			if err := json.NewEncoder(os.Stdout).Encode(reports); err != nil {
				return err
			}
		} else {
			a.Line(scan.Format(reports))
		}
		detected, registered := false, false
		for _, r := range reports {
			if r.Status == "error" || r.Status == "missing" && args[0] != "all" {
				return fmt.Errorf("incomplete scan: %s (%s)", r.Tool, r.Detail)
			}
			if r.Status == "findings" {
				detected = true
			}
			if r.Status != "missing" {
				registered = true
			}
		}
		if !registered {
			return errors.New("no installed scanners")
		}
		if detected {
			return findings
		}
	case "verify":
		if len(args) == 1 && args[0] == "fresh" {
			return printResult(k.VerifyFresh(ctx))
		}
		if len(args) > 0 {
			return errors.New("usage: verify [fresh]")
		}
		return printResult(k.Verify(ctx))
	case "docs", "schema", "draft":
		if len(args) < 2 || len(args) > 3 || cmd == "schema" && len(args) != 2 {
			return errors.New("supply a provider and type, e.g. hashicorp/random random_pet")
		}
		kind, name := "resource", args[1]
		if strings.HasPrefix(name, "data.") {
			kind = "data"
			name = strings.TrimPrefix(name, "data.")
		}
		if cmd == "draft" {
			if len(args) != 3 {
				return errors.New("usage: draft hashicorp/random random_integer port")
			}
			return printResult(tf.Draft(ctx, p, args[0], kind, name, args[2]))
		}
		if cmd == "schema" {
			return printResult(tf.Schema(ctx, p, args[0], kind, name))
		}
		v := ""
		if len(args) == 3 {
			v = args[2]
		}
		return printResult(tf.Docs(ctx, p, args[0], kind, name, v))
	case "web":
		return printResult(tools.Search(ctx, strings.Join(args, " ")))
	case "cloud":
		if len(args) != 1 {
			return errors.New("usage: cloud aws|azure|gcp")
		}
		return printResult(tools.Cloud(ctx, args[0]))
	case "controls":
		if len(args) != 1 {
			return errors.New("usage: controls aws_db_instance")
		}
		return printResult(policy.Guidance(args[0]))
	case "policy", "plan":
		evaluate := func(reader io.Reader) error {
			if cmd == "plan" {
				return printResult(tf.ReviewPlan(reader))
			}
			results, err := policy.Evaluate(ctx, reader)
			if err != nil {
				return err
			}
			if a.asJSON {
				if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
					return err
				}
			} else {
				a.Line(policy.Format(results))
			}
			for _, r := range results {
				if r.Status == "fail" {
					return findings
				}
			}
			return nil
		}
		if len(args) == 0 || args[0] == "-" {
			if a.interactive || term.IsTerminal(int(os.Stdin.Fd())) {
				return errors.New("pass a saved JSON plan or pipe terraform show -json to terra plan")
			}
			return evaluate(os.Stdin)
		}
		path := args[0]
		if !filepath.IsAbs(path) {
			path = filepath.Join(p.Root.Name(), path)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		return evaluate(f)
	default:
		return fmt.Errorf("unknown command %q. Try help", cmd)
	}
	return nil
}
