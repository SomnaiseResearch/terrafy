//go:build !windows

// Package proc runs child processes so that cancelling them stops their
// children too.
package proc

import (
	"os/exec"
	"syscall"
	"time"
)

// Group starts the command in its own process group and makes
// cancellation stop the whole group, grandchildren included (provider
// plugins, a background job of a script): SIGTERM first, SIGKILL three
// seconds later. Wait returns at most five seconds after cancellation even
// when a grandchild still holds the output pipes.
func Group(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		time.AfterFunc(3*time.Second, func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
		return nil
	}
	cmd.WaitDelay = 5 * time.Second
}
