//go:build windows

package tools

import (
	"os/exec"
	"time"
)

// setProcessGroup is a best effort on Windows: the process is killed and
// pipes are released after a delay.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.WaitDelay = 5 * time.Second
}
