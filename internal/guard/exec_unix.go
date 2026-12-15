//go:build !windows

package guard

import (
	"fmt"
	"os"
	"syscall"
)

// execReal replaces this process with the real binary, so signals, exit
// codes and the terminal behave as if the shim was not there.
func execReal(real string, args []string) int {
	argv := append([]string{real}, args...)
	if err := syscall.Exec(real, argv, os.Environ()); err != nil {
		fmt.Fprintf(os.Stderr, "terrafy guard: %v\n", err)
		return 126
	}
	return 0
}
