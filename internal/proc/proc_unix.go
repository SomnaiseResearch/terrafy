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
func Group(cmd *exec.Cmd) { group(cmd, syscall.SIGTERM, 3*time.Second, 5*time.Second) }

// Terraform is Group for Terraform and Terragrunt: SIGINT first, which
// lets Terraform write its state and release locks, SIGKILL ten seconds
// later.
func Terraform(cmd *exec.Cmd) { group(cmd, syscall.SIGINT, 10*time.Second, 15*time.Second) }

func group(cmd *exec.Cmd, first syscall.Signal, kill, wait time.Duration) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		_ = syscall.Kill(-cmd.Process.Pid, first)
		time.AfterFunc(kill, func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
		return nil
	}
	cmd.WaitDelay = wait
}
