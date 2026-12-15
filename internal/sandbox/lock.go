package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Exclusive runs fn while this process holds the machine-wide lock of an
// engine. The emulator container is shared by every Terrafy process on the
// machine; without the lock, one session that restarts it or applies
// resources with the same names breaks another session's apply. Callers
// hold it for a whole sequence (start, apply, destroy, stop), never nested.
func Exclusive(ctx context.Context, engine string, fn func() error) error {
	path := filepath.Join(lockDir(), "terrafy-sandbox-"+engine+".lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fn() // no lock file: run unlocked rather than not at all
	}
	defer f.Close()
	for {
		ok, err := tryLock(f)
		if err != nil {
			return fn()
		}
		if ok {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	defer unlock(f)
	return fn()
}

// lockDir is the same directory for every process on the machine: TMPDIR
// differs per shell and per run (evaluations set their own), and a lock
// file in it would lock nothing.
func lockDir() string {
	if runtime.GOOS == "windows" {
		return os.TempDir()
	}
	return "/tmp"
}
