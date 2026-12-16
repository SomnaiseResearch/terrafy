package eval

import (
	"os"
	"strings"
	"testing"
)

// TestErrorLineHidesTheHomeDirectory: error samples are published with
// the results, so the home directory, which names the person, reads ~.
func TestErrorLineHidesTheHomeDirectory(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || len(home) < 2 {
		t.Skip("no home directory")
	}
	got := errorLine("Not run: it reaches outside the project (" + home + "/.aws), which needs approval")
	if strings.Contains(got, home) || !strings.Contains(got, "(~/.aws)") {
		t.Errorf("errorLine = %q", got)
	}
}
