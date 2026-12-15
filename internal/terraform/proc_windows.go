//go:build windows

package terraform

import (
	"os/exec"

	"github.com/SomnaiseResearch/terra/internal/proc"
)

func setPgid(cmd *exec.Cmd) { proc.Terraform(cmd) }
