package cli

import (
	"strings"
	"testing"
)

// headlessArgs runs the prompt in args without the interface, on the
// scripted mock model in an empty directory: a run that gets past the
// checks costs nothing and changes nothing. --print= takes the prompt from
// the arguments (-p would take the next argument as the prompt).
func headlessArgs(t *testing.T, args ...string) []string {
	return append([]string{"--print=", "--model", "mock/scripted", "--cwd", t.TempDir()}, args...)
}

// TestRootFlagValues: --effort, --context and --theme fail with the values
// they take instead of being ignored.
func TestRootFlagValues(t *testing.T) {
	cases := []struct {
		flag, value, want string
	}{
		{"--effort", "maximum", `invalid --effort "maximum": use low, medium, high, xhigh or max`},
		{"--context", "manual", `invalid --context "manual": use self, auto or off`},
		{"--theme", "blue", `invalid --theme "blue": use auto, dark or light`},
	}
	for _, c := range cases {
		_, err := runCmd(t, newRoot(), headlessArgs(t, c.flag, c.value, "list the modules")...)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s %s: got %v, want %q", c.flag, c.value, err, c.want)
		}
	}
}

// TestMistypedCommand: one word close to a command name is a mistyped
// command, not a prompt for the agent; prompts keep working.
func TestMistypedCommand(t *testing.T) {
	for word, want := range map[string]string{"chek": "check", "Sacn": "scan", "reveiw": "review", "sandbx": "sandbox"} {
		_, err := runCmd(t, newRoot(), headlessArgs(t, word)...)
		if err == nil || err.Error() != `unknown command "`+word+`"; did you mean `+want+`?` {
			t.Errorf("%s: got %v", word, err)
		}
	}
	// Short words two steps from a command are prompts: "edit" and "lint"
	// are two from init, "diff" two from drift.
	for _, prompt := range [][]string{{"fix the bug"}, {"chek", "the", "bucket"}, {"hello"}, {"edit"}, {"lint"}, {"diff"}} {
		if _, err := runCmd(t, newRoot(), headlessArgs(t, prompt...)...); err != nil {
			t.Errorf("prompt %q: %v", prompt, err)
		}
	}
}

// TestUnknownArgumentsAreErrors: commands without arguments refuse them,
// and help, completion and config fail on a topic or subcommand they do
// not know instead of printing help with exit 0.
func TestUnknownArgumentsAreErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"version", "bogus"}, {"doctor", "bogus"}, {"sessions", "bogus"}, {"mcp", "bogus"}, {"config", "bogus"}, {"config", "show", "bogus"}, {"completion", "bogus"}} {
		want := `unknown command "bogus" for "terrafy ` + strings.Join(args[:len(args)-1], " ") + `"`
		if _, err := runCmd(t, newRoot(), args...); err == nil || err.Error() != want {
			t.Errorf("%v: got %v, want %q", args, err, want)
		}
	}
	if _, err := runCmd(t, newRoot(), "help", "bogus"); err == nil || err.Error() != `unknown help topic "bogus"` {
		t.Errorf("help bogus: got %v", err)
	}
	// What these commands take still works.
	for _, args := range [][]string{{"help"}, {"help", "scan"}, {"help", "mcp", "serve"}, {"config"}, {"completion"}, {"completion", "bash"}, {"version"}} {
		if _, err := runCmd(t, newRoot(), args...); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// TestModeHelpSaysNormal: the --mode help names the modes as errors and
// the interface do; default still works.
func TestModeHelpSaysNormal(t *testing.T) {
	if usage := newRoot().Flags().Lookup("mode").Usage; usage != "permission mode: normal, accept-edits, plan or auto" {
		t.Errorf("--mode help: %q", usage)
	}
	if _, err := runCmd(t, newRoot(), headlessArgs(t, "--mode", "default", "hello")...); err != nil {
		t.Errorf("--mode default: %v", err)
	}
}
