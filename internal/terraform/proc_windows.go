//go:build windows

package terraform

import (
	"os/exec"

	"github.com/SomnaiseResearch/terrafy/internal/proc"
)

func setPgid(cmd *exec.Cmd) { proc.Terraform(cmd) }
