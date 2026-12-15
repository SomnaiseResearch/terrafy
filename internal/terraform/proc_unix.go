//go:build !windows

package terraform

import (
	"os/exec"

	"github.com/SomnaiseResearch/terrafy/internal/proc"
)

// setPgid runs Terraform in its own process group; SIGINT lets it release
// state locks before it exits.
func setPgid(cmd *exec.Cmd) { proc.Terraform(cmd) }
