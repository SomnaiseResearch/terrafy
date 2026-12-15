//go:build !windows

package scan

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A scanner that times out takes its child processes with it.
func TestTimeoutKillsScannerChildren(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	_, _, _, err := run(context.Background(), Env{Timeout: 700 * time.Millisecond}, dir, nil,
		"sh", "-c", "sleep 30 & echo $! > "+pidFile+"; wait")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected a timeout, got %v", err)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	time.Sleep(200 * time.Millisecond)
	if syscall.Kill(pid, 0) == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("child %d survived the scanner's timeout", pid)
	}
}
