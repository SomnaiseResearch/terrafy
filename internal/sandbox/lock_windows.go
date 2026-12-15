//go:build windows

package sandbox

import "os"

// Windows: no cross-process lock; sessions should not share an engine.
func tryLock(*os.File) (bool, error) { return true, nil }

func unlock(*os.File) {}
