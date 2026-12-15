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

	"github.com/SomnaiseResearch/terrafy/internal/shellsafe"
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
		"There is no interactive input; pass flags like -input=false. Default timeout 120 s, maximum 1800 s. " +
		"With run_in_background the command runs on while you work (a long plan, a test suite, a local server): you get a shell id, " +
		"read new output with shell_output, stop it with kill_shell, and are told when it ends."
}
func (BashTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"command":{"type":"string","description":"The command line, run with bash -c"},
"description":{"type":"string","description":"Five to ten words saying what the command does"},
"timeout":{"type":"integer","description":"Timeout in seconds (default 120, max 1800); background commands have none"},
"run_in_background":{"type":"boolean","description":"Run the command in the background and return at once with its shell id"}},
"required":["command"],"additionalProperties":false}`)
}
func (BashTool) Kind() Kind { return KindExecute }

type bashInput struct {
	Command     string `json:"command"`
	Description string `json:"description"`
	Timeout     int    `json:"timeout"`
	Background  bool   `json:"run_in_background"`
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
		RuleHint:  ruleHint(an),
	}
	// Every existing file the command names, in its arguments or anywhere in
	// its text (script code such as python -c "open('terraform.tfstate')"),
	// with globs, brace lists, $HOME and cd targets resolved: protected
	// files need approval, and so does anything outside the project.
	refs := analyzeRefs(env, in.Command, an)
	a.Paths = refs.files
	if len(refs.outside) > 0 {
		// Allowing this for the session covers this command only, not
		// every search of other directories.
		a.RuleHint = "bash(" + strings.Join(parts, " && ") + ")"
		a.Outside = refs.outside
		a.Reasons = append(a.Reasons, "outside the project: "+strings.Join(refs.outside, ", "))
	}
	if s := append(secretPrinters(an), an.Secrets...); len(s) > 0 {
		a.Sensitive = s
		a.Reasons = append(a.Reasons, s...)
	}
	return a, nil
}

// harmlessPaths are system paths that commands use without reaching into
// anyone's files.
var harmlessPaths = map[string]bool{
	"/dev/null": true, "/dev/stdin": true, "/dev/stdout": true, "/dev/stderr": true,
	"/dev/tty": true, "/dev/zero": true, "/dev/random": true, "/dev/urandom": true,
}

// ruleHint suggests the rule "allow for this session" adds: the first
// command that needs approval, with its subcommand and first arguments
// (terraform -chdir=infra init, git push origin), so the rule does not
// cover every use of the program.
func ruleHint(an shellsafe.Analysis) string {
	for _, c := range an.Commands {
		if c.Risk == shellsafe.Safe || len(c.Args) == 0 {
			continue
		}
		words := []string{c.Args[0]}
		positional := 0
		for _, a := range c.Args[1:] {
			if len(words) == 5 || positional == 2 {
				break
			}
			words = append(words, a)
			if !strings.HasPrefix(a, "-") {
				positional++
			}
		}
		return "bash(" + strings.Join(words, " ") + "*)"
	}
	return "bash(" + strings.TrimSpace(firstLine(an.Line)) + ")"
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
	prog, args := env.Sandbox.Command(shell, command)
	cmd := exec.CommandContext(cctx, prog, args...)
	cmd.Dir = env.WorkDir
	cmd.Env = append(CommandEnv(env.ExtraEnv), env.ShellEnv...)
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
		if prog != shell && strings.Contains(d.Output, "Operation not permitted") {
			d.Output += "\n[The shell sandbox refuses reads of state files and private keys. terraform, git and ssh run outside it when the rest of the line only reads files it names (no scripts or variables); use tf_state to inspect state.]"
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
	if in.Background {
		if env.Shells == nil {
			return Errorf("commands cannot run in the background here; run it in the foreground")
		}
		sh, err := env.Shells.Start(env, in.Command, in.Description)
		if err != nil {
			return Errorf("cannot start the command: %v", err)
		}
		return &Result{
			Content: fmt.Sprintf("Started %s in the background. Read its new output with shell_output (id %s, wait up to 600 s for it to end), stop it with kill_shell; you are told when it ends.", sh.ID, sh.ID),
			Summary: "started " + sh.ID + " in the background",
		}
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
	shown := env.Limit(hideProtectedLines(env, output))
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
	for _, w := range pathWordRE.FindAllString(command, -1) {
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
		if len(content) < 16 {
			continue // tiny files (a version number) may appear in output by chance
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
