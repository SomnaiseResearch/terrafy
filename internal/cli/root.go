// Package cli implements the terra command line.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"

	// Extensions register themselves with the app.
	_ "github.com/SomnaiseResearch/terrafy/internal/mcpclient"
	_ "github.com/SomnaiseResearch/terrafy/internal/skills"
	_ "github.com/SomnaiseResearch/terrafy/internal/tftools"
)

type rootFlags struct {
	print        string
	printSet     bool
	outputFormat string
	model        string
	effort       string
	mode         string
	maxTurns     int
	trust        bool
	cont         bool
	resume       string
	appendSystem string
	cwd          string
	contextMode  string
	allow        []string
	theme        string
	target       string
	goal         string
	goalRounds   int
}

// exitError carries a process exit code.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit %d", e.code) }

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	cmd := newRoot()
	if err := cmd.Execute(); err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			return ee.code
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

func newRoot() *cobra.Command {
	f := &rootFlags{}
	cmd := &cobra.Command{
		Use:   brand.Binary + " [prompt]",
		Short: brand.Name + ", " + brand.Tagline,
		Long: brand.Name + " is a coding agent specialized in Terraform and OpenTofu for AWS, Azure and Google Cloud.\n" +
			"It grounds code in real provider schemas, verifies it with validate, plan, lint and security scanners,\n" +
			"and never applies to real clouds unless you unlock it.",
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       buildinfo.Get().String(),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := f.check(); err != nil {
				return err
			}
			if name := mistypedCommand(cmd, args); name != "" {
				return fmt.Errorf("unknown command %q; did you mean %s?", args[0], name)
			}
			f.printSet = cmd.Flags().Changed("print")
			prompt := strings.Join(args, " ")
			if f.goal != "" && !f.printSet {
				// A goal runs to completion without the interface.
				f.printSet = true
				if prompt == "" {
					prompt = f.goal
				}
			}
			if f.printSet {
				if f.print != "" {
					prompt = strings.TrimSpace(f.print + " " + prompt)
				}
				if prompt == "" || prompt == "-" {
					data, err := io.ReadAll(os.Stdin)
					if err != nil {
						return err
					}
					prompt = strings.TrimSpace(string(data))
				}
				if prompt == "" {
					return errors.New("no prompt given: pass it as an argument, with -p, or on stdin")
				}
				return runHeadless(cmd.Context(), f, prompt)
			}
			return runInteractive(cmd.Context(), f, prompt)
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&f.print, "print", "p", "", "run one prompt without the interface and print the result")
	fl.Lookup("print").NoOptDefVal = ""
	fl.StringVar(&f.outputFormat, "output-format", "text", "headless output: text, json or stream-json")
	fl.StringVarP(&f.model, "model", "m", "", "model as provider/model, e.g. anthropic/claude-opus-5-5 or deepseek/deepseek-flash")
	fl.StringVar(&f.effort, "effort", "", "reasoning effort: low, medium, high, xhigh or max")
	fl.StringVar(&f.mode, "mode", "", "permission mode: normal, accept-edits, plan or auto")
	fl.IntVar(&f.maxTurns, "max-turns", 0, "maximum model requests per prompt")
	fl.BoolVar(&f.trust, "trust", false, "trust this project's configuration (hooks, MCP servers, allow rules)")
	fl.BoolVarP(&f.cont, "continue", "c", false, "continue the most recent session in this project")
	fl.StringVarP(&f.resume, "resume", "r", "", "resume a session by id")
	fl.StringVar(&f.appendSystem, "append-system-prompt", "", "text appended to the system prompt")
	fl.StringVar(&f.cwd, "cwd", "", "working directory")
	fl.StringVar(&f.contextMode, "context", "", "context management: self, auto or off")
	fl.StringSliceVar(&f.allow, "allow", nil, "extra allow rule, e.g. 'bash(terraform plan*)' (repeatable)")
	fl.StringVar(&f.theme, "theme", "", "color theme: auto, dark or light")
	fl.StringVar(&f.target, "target", "", "deployment target: sandbox (local emulator only), cloud (real accounts, every apply confirmed) or none (plan only)")
	fl.StringVar(&f.goal, "goal", "", "keep working until an independent check confirms this goal (implies headless mode when no prompt is given)")
	fl.IntVar(&f.goalRounds, "goal-rounds", 0, "how often the goal check may send the agent back to work (default 8)")

	cmd.AddCommand(newDoctorCmd(), newVersionCmd(), newSessionsCmd(), newConfigCmd())
	for _, fn := range extraCommands {
		cmd.AddCommand(fn())
	}
	strictHelpCommands(cmd)
	cmd.SetContext(signalContext())
	return cmd
}

// strictHelpCommands makes cobra's help and completion commands fail on a
// topic or subcommand they do not know; they printed help with exit 0.
func strictHelpCommands(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		switch c.Name() {
		case "help":
			show := c.Run
			c.Run = nil
			c.RunE = func(c *cobra.Command, args []string) error {
				if target, rest, err := c.Root().Find(args); err != nil || target == nil || len(rest) > 0 {
					return fmt.Errorf("unknown help topic %q", strings.Join(args, " "))
				}
				show(c, args)
				return nil
			}
		case "completion":
			// Its Args (cobra.NoArgs) are checked only when it can run.
			c.RunE = func(c *cobra.Command, args []string) error { return c.Help() }
		}
	}
}

// check rejects flag values the session would ignore, before the
// interface, the trust question or the first-start setup appear.
func (f *rootFlags) check() error {
	var errs []error
	if f.effort != "" {
		errs = append(errs, oneOf("effort", f.effort, "low", "medium", "high", "xhigh", "max"))
	}
	if f.contextMode != "" {
		errs = append(errs, oneOf("context", f.contextMode, agent.ContextSelf, agent.ContextAuto, agent.ContextOff))
	}
	if f.theme != "" {
		errs = append(errs, oneOf("theme", f.theme, "auto", "dark", "light"))
	}
	return firstError(errs...)
}

// mistypedCommand returns the command that a single argument was most
// likely meant to be: a word of up to five letters one step from a command
// name, a longer word up to two steps. Steps are edits or swapped
// neighbours, so "sacn" is one step from "scan". A prompt of several
// words, or a word farther away ("edit" is two steps from "init"), stays a
// prompt.
func mistypedCommand(root *cobra.Command, args []string) string {
	if len(args) != 1 || args[0] == "" || args[0] == "-" || strings.ContainsAny(args[0], " \t\n") {
		return ""
	}
	word := strings.ToLower(args[0])
	limit := 1
	if len([]rune(word)) > 5 {
		limit = 2
	}
	best, bestDist := "", limit+1
	for _, c := range root.Commands() {
		if !c.IsAvailableCommand() {
			continue
		}
		for _, name := range append([]string{c.Name()}, c.Aliases...) {
			if d := editDistance(word, strings.ToLower(name)); d < bestDist {
				best, bestDist = c.Name(), d
			}
		}
	}
	return best
}

// editDistance counts the insertions, deletions, substitutions and swaps of
// neighbouring letters that turn a into b (optimal string alignment).
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(ra)][len(rb)]
}

// extraCommands are registered by other files of this package.
var extraCommands []func() *cobra.Command

func signalContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM)
	go func() {
		<-ch
		cancel()
	}()
	return ctx
}

func appOptions(f *rootFlags, interactive bool) app.Options {
	return app.Options{
		Cwd:                f.cwd,
		Model:              f.model,
		Effort:             f.effort,
		Mode:               f.mode,
		Trust:              f.trust,
		Continue:           f.cont,
		Resume:             f.resume,
		AppendSystemPrompt: f.appendSystem,
		MaxTurns:           f.maxTurns,
		ContextMode:        f.contextMode,
		Target:             f.target,
		Interactive:        interactive,
	}
}

// terminalWidth returns the width of stdout, or 0 when it is not a terminal.
func terminalWidth() int {
	w, _, err := term.GetSize(os.Stdout.Fd())
	if err != nil {
		return 0
	}
	return w
}
