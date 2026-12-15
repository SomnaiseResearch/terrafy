//go:build windows

package scan

import "os/exec"

func ownGroup(*exec.Cmd) {}
