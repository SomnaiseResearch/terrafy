package tools

import (
	"os/exec"

	"github.com/SomnaiseResearch/terrafy/internal/proc"
)

// setProcessGroup starts the command in its own process group and makes
// cancellation kill the whole group, including grandchildren such as
// provider plugins.
func setProcessGroup(cmd *exec.Cmd) { proc.Group(cmd) }
