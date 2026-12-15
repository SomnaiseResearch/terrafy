package cli

import (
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
