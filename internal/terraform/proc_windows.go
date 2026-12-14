//go:build windows

package terraform

import (
	"os/exec"
	"time"
)

func setPgid(cmd *exec.Cmd) { cmd.WaitDelay = 15 * time.Second }
