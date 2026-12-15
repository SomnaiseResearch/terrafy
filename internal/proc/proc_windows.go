//go:build windows

// Package proc runs child processes so that cancelling them stops their
// children too.
package proc

import (
	"os/exec"
	"time"
)

// Group is a best effort on Windows: the process is killed and the pipes
// are released after a delay.
func Group(cmd *exec.Cmd) { cmd.WaitDelay = 5 * time.Second }

// Terraform is Group for Terraform and Terragrunt.
func Terraform(cmd *exec.Cmd) { cmd.WaitDelay = 15 * time.Second }
