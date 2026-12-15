//go:build windows

package guard

import (
	"errors"
	"os"
	"os/exec"
)

// execReal runs the real binary as a child and passes its exit code on.
func execReal(real string, args []string) int {
	cmd := exec.Command(real, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		return 126
	}
	return 0
}
