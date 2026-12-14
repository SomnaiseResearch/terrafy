// Package ui renders a scrollback-friendly terminal with an in-memory history.
package ui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/agent"
	"github.com/SomnaiseResearch/terra/internal/tools"
	"golang.org/x/term"
)

const (
	violet = "38;5;141"
	mint   = "38;5;121"
	blue   = "38;5;111"
	dim    = "38;5;245"
	amber  = "38;5;215"
	rose   = "38;5;210"
	bold   = "1"
)

var Commands = []string{"help", "edit", "run", "doctor", "model", "inspect", "check", "review", "verify", "draft", "schema", "docs", "policy", "controls", "plan", "web", "cloud", "rename", "impact", "diff", "save", "discard", "clear", "status", "exit"}

type Console struct {
	tty   *term.Terminal
	color bool
	width int
	Out   io.Writer
}

func New(interactive bool) *Console {
	c := &Console{Out: os.Stdout, width: 76}
	_, noColor := os.LookupEnv("NO_COLOR")
	c.color = term.IsTerminal(int(os.Stdout.Fd())) && !noColor && os.Getenv("TERM") != "dumb"
	if interactive {
		c.tty = term.NewTerminal(struct {
			io.Reader
			io.Writer
		}{os.Stdin, os.Stdout}, "")
		c.tty.AutoCompleteCallback = complete
		c.resize()
	}
	return c
}

func complete(line string, pos int, key rune) (string, int, bool) {
	if key != '\t' || pos != len(line) || !strings.HasPrefix(line, "/") {
		return "", 0, false
	}
	var matches []string
	for _, cmd := range Commands {
		if strings.HasPrefix("/"+cmd, line) {
			matches = append(matches, "/"+cmd)
		}
	}
	if len(matches) == 1 {
		next := matches[0] + " "
		return next, len(next), true
	}
	return "", 0, false
}

func (c *Console) resize() {
	if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
		c.width = min(max(w-2, 20), 88)
		_ = c.tty.SetSize(w, h)
	}
}
func (c *Console) paint(code, s string) string {
	if !c.color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}
func (c *Console) Line(text string) { fmt.Fprintln(c.Out, tools.Clean(strings.TrimRight(text, "\n"))) }
func (c *Console) Fail(err error) {
	fmt.Fprintln(os.Stderr, c.paint(rose, "  ! ")+tools.Clean(err.Error()))
}
func (c *Console) Notice(text string) { fmt.Fprintln(c.Out, c.paint(mint, "  ✓ ")+tools.Clean(text)) }
func (c *Console) Log(name, detail string) {
	fmt.Fprintln(os.Stderr, c.paint(violet, "  ↳ ")+c.paint(bold, tools.Clean(name))+"  "+tools.Clean(strings.TrimSpace(detail)))
}
func (c *Console) Step(step, max, tokens int) {
	fmt.Fprintln(os.Stderr, c.paint(dim, fmt.Sprintf("  ◌  model %02d/%02d   ·   %d tokens", step, max, tokens)))
}
func (c *Console) Banner(s *agent.Session, version string) {
	k := s.Kit
	model := s.Config.Model
	if s.Config.Ready() != nil {
		model = "local tools · /doctor"
	}
	paths, _ := k.Project.Files(true)
	fmt.Fprintln(c.Out)
	for i, row := range []string{"    ▄██▄    ", "  ▄██▀▀██▄  ", "  ▀██▄▄██▀  ", "    ▀██▀    "} {
		detail := []string{c.paint(bold, "T E R R A") + "   " + c.paint(dim, "v"+version),
			c.paint(dim, "Terraform coding agent"),
			tools.Clean(filepath.Base(k.Project.Root.Name())) + c.paint(dim, fmt.Sprintf("   ·   %d HCL files", len(paths))),
			c.paint(mint, tools.Clean(model))}[i]
		fmt.Fprintln(c.Out, c.paint([]string{violet, violet, blue, mint}[i], row)+"  "+detail)
	}
	fmt.Fprintln(c.Out)
	c.Line("  Ask for a change, or try /inspect · /check · /help")
}
func (c *Console) Read(prompt string) (string, error) {
	if c.tty == nil {
		return "", io.EOF
	}
	c.resize()
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", err
	}
	defer term.Restore(fd, state)
	c.tty.SetBracketedPasteMode(true)
	defer c.tty.SetBracketedPasteMode(false)
	c.tty.SetPrompt(prompt)
	s, err := c.tty.ReadLine()
	if errors.Is(err, term.ErrPasteIndicator) {
		err = nil
	}
	return strings.TrimSpace(s), err
}
func (c *Console) Prompt(s *agent.Session) (string, error) {
	count := len(s.Kit.Project.Pending)
	status := fmt.Sprintf("%d staged · %d tokens", count, s.Tokens)
	if count > 0 {
		status += " · " + s.Kit.Verdict
	}
	c.resize()
	fmt.Fprintln(c.Out, c.paint(dim, "  "+strings.Repeat("─", c.width-2)))
	fmt.Fprintln(c.Out, c.paint(dim, "  "+status))
	return c.Read(c.paint(violet, "  ❯ "))
}
func (c *Console) Confirm(action, detail string) bool {
	if c.tty == nil {
		return false
	}
	fmt.Fprintln(c.Out, c.paint(amber, "  ? "+tools.Clean(action)))
	c.Line(detail)
	s, err := c.Read(c.paint(amber, "  Allow once? [y/N] "))
	return err == nil && (s == "y" || s == "yes")
}
func (c *Console) Diff(diff string) {
	if diff == "" {
		c.Line("No pending changes.")
		return
	}
	for _, line := range strings.Split(strings.TrimSuffix(tools.Clean(diff), "\n"), "\n") {
		color := ""
		switch {
		case strings.HasPrefix(line, "@@"):
			color = blue
		case strings.HasPrefix(line, "+"):
			color = mint
		case strings.HasPrefix(line, "-"):
			color = rose
		}
		if color != "" {
			line = c.paint(color, line)
		}
		fmt.Fprintln(c.Out, line)
	}
}
func (c *Console) Help() {
	for _, row := range [][2]string{
		{"edit TASK", "Require a real staged change"},
		{"run COMMAND", "Test pending code in a temporary source copy"},
		{"inspect", "Map modules, provider locks and references"},
		{"check", "Review code quality and security locally"},
		{"review all|test|SCANNER", "Check the proposed files with external tools"},
		{"verify [fresh]", "Validate a copy, fresh downloads dependencies"},
		{"draft PROVIDER TYPE NAME", "Generate typed HCL from installed schema"},
		{"rename TYPE.OLD NEW", "Stage references and a moved block"},
		{"schema PROVIDER TYPE", "Show installed arguments and nested blocks"},
		{"docs PROVIDER TYPE [VER]", "Read release-matched documentation"},
		{"controls TYPE", "Show security criteria before coding"},
		{"policy FILE.json", "Evaluate AWS, Azure and GCP controls"},
		{"plan FILE.json", "Review a saved JSON plan locally"},
		{"cloud aws|azure|gcp", "Inspect active CLI context"},
		{"web QUERY", "Search via Brave"},
		{"model PROVIDER [MODEL]", "Switch providers and clear conversation history"},
		{"doctor", "Check model and tool availability"},
		{"impact", "Check moves and potential address loss"},
		{"diff · /save · /discard", "Review and control the proposal"},
		{"status · /clear · /exit", "Manage this conversation"},
	} {
		fmt.Fprintf(c.Out, "  %s  %s\n", c.paint(violet, fmt.Sprintf("/%-26s", row[0])), row[1])
	}
}
