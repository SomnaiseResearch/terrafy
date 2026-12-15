package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terra/internal/shellsafe"
)

// BashTool runs shell commands.
type BashTool struct {
	// AllowApply mirrors permissions.allow_apply.
	AllowApply bool
}

func (BashTool) Name() string { return "bash" }
func (BashTool) Description() string {
	return "Run a shell command in the project directory and return its output and exit code. " +
		"Commands are classified before they run: read-only commands run directly, others need approval, and " +
		"terraform apply/destroy against real clouds is blocked (use sandbox_apply for the local emulator). " +
		"Prefer the dedicated tools (read, grep, glob, tf_validate, tf_plan, scan) when they fit. " +
		"There is no interactive input; pass flags like -input=false. Default timeout 120 s, maximum 1800 s."
}
func (BashTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"command":{"type":"string","description":"The command line, run with bash -c"},
"description":{"type":"string","description":"Five to ten words saying what the command does"},
"timeout":{"type":"integer","description":"Timeout in seconds (default 120, max 1800)"}},
"required":["command"],"additionalProperties":false}`)
}
func (BashTool) Kind() Kind { return KindExecute }

type bashInput struct {
	Command     string `json:"command"`
	Description string `json:"description"`
	Timeout     int    `json:"timeout"`
}

// CommandDisplay is the UI payload of a command run.
type CommandDisplay struct {
	Command  string
	ExitCode int
	Output   string
	Duration time.Duration
	TimedOut bool
}

func riskOf(r shellsafe.Risk) Risk {
	switch r {
	case shellsafe.Safe:
		return RiskSafe
	case shellsafe.Normal:
		return RiskNormal
	case shellsafe.Dangerous:
		return RiskDangerous
	default:
		return RiskForbidden
	}
}

func (t BashTool) Describe(env *Env, input json.RawMessage) (Action, error) {
	var in bashInput
	if err := Decode(input, &in); err != nil {
		return Action{}, err
	}
	an := shellsafe.Analyze(in.Command, shellsafe.Options{AllowApply: t.AllowApply})
	summary := in.Description
	if summary == "" {
		summary = firstLine(in.Command)
	}
	var parts []string
	var risks []Risk
	for _, c := range an.Commands {
		parts = append(parts, strings.Join(c.Args, " "))
		risks = append(risks, riskOf(c.Risk))
	}
	a := Action{
		Parts:     parts,
		PartRisks: risks,
		Tool:      "bash",
		Kind:      KindExecute,
		Risk:      riskOf(an.Risk),
		Summary:   summary,
		Target:    in.Command,
		Preview:   in.Command,
		Reasons:   an.Reasons,
		RuleHint:  "bash(" + commandPrefix(an) + "*)",
	}
	// Every existing file the command text names, also inside script code
	// such as python -c "open('terraform.tfstate')", so protected paths
	// (state, credentials, keys) are refused for commands as for file tools.
	a.Paths = namedFiles(env, in.Command)
	if out := outsidePaths(env, an); len(out) > 0 {
		a.Outside = out
		if a.Risk < RiskNormal {
			a.Risk = RiskNormal
		}
		a.Reasons = append(a.Reasons, "outside the project: "+strings.Join(out, ", "))
	}
	return a, nil
}

// harmlessPaths are system paths that commands use without reaching into
// anyone's files.
var harmlessPaths = map[string]bool{
	"/dev/null": true, "/dev/stdin": true, "/dev/stdout": true, "/dev/stderr": true,
	"/dev/tty": true, "/dev/zero": true, "/dev/random": true, "/dev/urandom": true,
}

// outsidePaths returns the existing files and directories outside the
// project that a command names in its arguments. Only paths that exist
// count, so a grep pattern such as "/aws/lambda" is not taken for one.
func outsidePaths(env *Env, an shellsafe.Analysis) []string {
	if env == nil || env.Root == "" {
		return nil
	}
	home, _ := os.UserHomeDir()
	var out []string
	seen := map[string]bool{}
	for _, c := range an.Commands {
		for i, arg := range c.Args {
			if i == 0 {
				continue // the program itself
			}
			if j := strings.Index(arg, "="); j > 0 && strings.HasPrefix(arg, "-") {
				arg = arg[j+1:]
			}
			if arg == "" || strings.HasPrefix(arg, "-") || strings.Contains(arg, "://") {
				continue
			}
			switch {
			case arg == "~" || strings.HasPrefix(arg, "~/"):
				if home == "" {
					continue
				}
				arg = filepath.Join(home, strings.TrimPrefix(arg, "~"))
			case strings.HasPrefix(arg, "$HOME") || strings.HasPrefix(arg, "${HOME}"):
				if home == "" {
					continue
				}
				arg = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(arg, "${HOME}"), "$HOME"))
			case strings.HasPrefix(arg, "/"), strings.Contains(arg, ".."):
			default:
				continue
			}
			if k := strings.IndexAny(arg, "*?[{$"); k >= 0 {
				arg = arg[:k] // the fixed part of a glob or expansion
				if !strings.HasSuffix(arg, "/") {
					arg = filepath.Dir(arg)
				}
			}
			if arg == "" {
				continue
			}
			abs := arg
			if !filepath.IsAbs(abs) {
				abs = filepath.Join(env.WorkDir, abs)
			}
			abs = filepath.Clean(abs)
			if harmlessPaths[abs] || withinReal(env, abs) || seen[abs] {
				continue
			}
			if _, err := os.Stat(abs); err != nil {
				continue
			}
			seen[abs] = true
			out = append(out, abs)
		}
	}
	return out
}

// commandPrefix suggests a rule prefix: the first command and its subcommand.
func commandPrefix(an shellsafe.Analysis) string {
	if len(an.Commands) == 0 || len(an.Commands[0].Args) == 0 {
		return ""
	}
	args := an.Commands[0].Args
	var words []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") || strings.ContainsAny(a, "/.=") && len(words) > 0 {
			break
		}
		words = append(words, a)
		if len(words) == 2 {
			break
		}
	}
	return strings.Join(words, " ")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + " ..."
	}
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	return s
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07`)

// StripANSI removes terminal escape sequences.
func StripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }

// CommandEnv returns the environment for commands started by tools.
func CommandEnv(extra []string) []string {
	envv := os.Environ()
	envv = append(envv,
		"TF_IN_AUTOMATION=1",
		"TF_INPUT=0",
		"CHECKPOINT_DISABLE=1",
		"PAGER=cat",
		"GIT_PAGER=cat",
		"AWS_PAGER=",
		"GIT_TERMINAL_PROMPT=0",
		"NO_COLOR=1",
	)
	return append(envv, extra...)
}

// streamBuffer collects output, forwards it to the UI and keeps memory bounded.
type streamBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	total int
	emit  func(string)
}

const maxCaptured = 4 << 20

func (s *streamBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total += len(p)
	if s.emit != nil {
		s.emit(StripANSI(string(p)))
	}
	if s.buf.Len()+len(p) > maxCaptured {
		// Keep the tail: drop the oldest half.
		keep := s.buf.Bytes()[s.buf.Len()/2:]
		nb := bytes.Buffer{}
		nb.WriteString("[... earlier output dropped ...]\n")
		nb.Write(keep)
		s.buf = nb
	}
	s.buf.Write(p)
	return len(p), nil
}

func (s *streamBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return StripANSI(s.buf.String())
}

// RunCommand executes a command line with bash and returns its display data.
func RunCommand(ctx context.Context, env *Env, command string, timeout time.Duration) *CommandDisplay {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	shell := "/bin/bash"
	if _, err := os.Stat(shell); err != nil {
		shell = "sh"
	}
	cmd := exec.CommandContext(cctx, shell, "-c", command)
	cmd.Dir = env.WorkDir
	cmd.Env = CommandEnv(env.ExtraEnv)
	cmd.Stdin = nil
	setProcessGroup(cmd)
	out := &streamBuffer{}
	if env.Emit != nil {
		callID := env.CallID
		out.emit = func(s string) { env.Emit(Progress{CallID: callID, Text: s}) }
	}
	cmd.Stdout, cmd.Stderr = out, out
	start := time.Now()
	err := cmd.Run()
	d := &CommandDisplay{Command: command, Duration: time.Since(start), Output: out.String()}
	if cctx.Err() == context.DeadlineExceeded {
		d.TimedOut = true
		d.ExitCode = -1
		return d
	}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			d.ExitCode = ee.ExitCode()
		} else {
			d.ExitCode = -1
			d.Output += "\n" + err.Error()
		}
	}
	return d
}

func (t BashTool) Run(ctx context.Context, env *Env, input json.RawMessage) *Result {
	var in bashInput
	if err := Decode(input, &in); err != nil {
		return Errorf("%v", err)
	}
	if strings.TrimSpace(in.Command) == "" {
		return Errorf("command is empty")
	}
	timeout := time.Duration(in.Timeout) * time.Second
	if timeout > 1800*time.Second {
		timeout = 1800 * time.Second
	}
	d := RunCommand(ctx, env, in.Command, timeout)
	if ctx.Err() != nil {
		return &Result{Content: "Command interrupted by the user.", IsError: true, Summary: "interrupted", Display: d}
	}
	var b strings.Builder
	output := strings.TrimRight(d.Output, "\n")
	if output == "" {
		output = "(no output)"
	}
	shown := env.Limit(output)
	b.WriteString(shown)
	markShownFiles(env, in.Command, shown)
	switch {
	case d.TimedOut:
		fmt.Fprintf(&b, "\n\n[timed out after %s]", timeout)
	case d.ExitCode != 0:
		fmt.Fprintf(&b, "\n\n[exit code %d]", d.ExitCode)
	}
	summary := fmt.Sprintf("exit %d in %s", d.ExitCode, d.Duration.Round(100*time.Millisecond))
	if d.TimedOut {
		summary = "timed out"
	}
	return &Result{Content: b.String(), IsError: d.ExitCode != 0, Summary: summary, Display: d}
}

var _ io.Writer = (*streamBuffer)(nil)

// withinReal is Within that also compares resolved symlinks (on macOS /tmp
// and /var are links into /private).
func withinReal(env *Env, abs string) bool {
	if env.Within(abs) {
		return true
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return false
	}
	for _, d := range append([]string{env.Root}, env.Allowed...) {
		if under(d, real) {
			return true
		}
		if rd, err := filepath.EvalSymlinks(d); err == nil && under(rd, real) {
			return true
		}
	}
	return false
}

// pathWordRE finds words that may name a file: they contain a dot or a
// slash.
var pathWordRE = regexp.MustCompile(`[A-Za-z0-9_.~/@+-]*[./][A-Za-z0-9_.~/@+-]*`)

// namedFiles returns the existing files and directories that a command
// line names anywhere in its text, as absolute paths.
func namedFiles(env *Env, command string) []string {
	if env == nil {
		return nil
	}
	home, _ := os.UserHomeDir()
	var out []string
	seen := map[string]bool{}
	for _, w := range pathWordRE.FindAllString(command, 200) {
		if len(w) > 300 || w == "." || w == ".." || strings.Contains(w, "://") {
			continue
		}
		p := w
		switch {
		case p == "~" || strings.HasPrefix(p, "~/"):
			if home == "" {
				continue
			}
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		case !filepath.IsAbs(p):
			if env.WorkDir == "" {
				continue
			}
			p = filepath.Join(env.WorkDir, p)
		}
		p = filepath.Clean(p)
		if seen[p] {
			continue
		}
		if _, err := os.Stat(p); err != nil {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// readerRE finds commands that print file contents.
var readerRE = regexp.MustCompile(`(^|[\s;|&(])(cat|nl|bat|head|tail|sed|awk|less|more)(\s|$)`)

// lineNumberRE matches the prefixes of cat -n and nl.
var lineNumberRE = regexp.MustCompile(`(?m)^ *\d+\t`)

// markShownFiles records project files whose whole content a command
// printed and the model saw, so an agent that read files with cat *.tf can
// edit them without reading them again. Partial output never counts.
func markShownFiles(env *Env, command, shown string) {
	if env == nil || env.Files == nil || env.WorkDir == "" || len(shown) < 2 || !readerRE.MatchString(command) {
		return
	}
	candidates := map[string]bool{}
	for _, p := range namedFiles(env, command) {
		candidates[p] = true
	}
	// Globs such as *.tf in the command, expanded like the shell would.
	for _, w := range strings.Fields(command) {
		w = strings.Trim(w, `"';()`)
		if strings.ContainsAny(w, "*?[") && !strings.Contains(w, "..") {
			matches, _ := filepath.Glob(filepath.Join(env.WorkDir, w))
			for _, m := range matches {
				candidates[m] = true
			}
		}
	}
	// Names that loops print as headers (=== main.tf).
	for _, p := range namedFiles(env, shown) {
		candidates[p] = true
	}
	numbered := ""
	for p := range candidates {
		if !env.Within(p) {
			continue
		}
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > 512<<10 {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		content := strings.TrimRight(string(data), "\n")
		if content == "" {
			continue
		}
		if strings.Contains(shown, content) {
			env.Files.MarkRead(p)
			continue
		}
		if numbered == "" {
			numbered = lineNumberRE.ReplaceAllString(shown, "")
		}
		if strings.Contains(numbered, content) {
			env.Files.MarkRead(p)
		}
	}
}
