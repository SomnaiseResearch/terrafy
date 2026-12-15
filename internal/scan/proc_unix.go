//go:build !windows

package scan

import (
	"os/exec"
	"syscall"
	"time"
)

// ownGroup runs a scanner in its own process group and kills the whole
// group when its context ends: TFLint's rule plugins and other helpers
// otherwise outlive a scanner that hit its timeout.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
}
