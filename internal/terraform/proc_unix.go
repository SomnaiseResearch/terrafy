//go:build !windows

package terraform

import (
	"os/exec"
	"syscall"
	"time"
)

func setPgid(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// SIGINT lets Terraform release state locks before exiting.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
		time.AfterFunc(10*time.Second, func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
		return nil
	}
	cmd.WaitDelay = 15 * time.Second
}
