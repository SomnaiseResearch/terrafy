package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// WithSources provides a disposable copy for testing the proposal. Copy files
// instead of hard-linking them so writes by a build cannot modify the originals.
func (p *Project) WithSources(run func(dir string) ([]byte, error)) ([]byte, error) {
	files, err := p.Files(false)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "terra-source-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	remaining := 64 << 20
	for _, path := range files {
		c, staged := p.Pending[path]
		if staged {
			if err := p.unchanged(path); err != nil {
				return nil, err
			}
		} else {
			c, err = p.disk(path)
			if err != nil {
				return nil, err
			}
			if !c.Exists {
				return nil, fmt.Errorf("%s disappeared while copying sources", path)
			}
		}
		remaining -= len(c.After)
		if remaining < 0 {
			return nil, errors.New("source snapshot exceeds 64 MiB, use a smaller project root")
		}
		dest := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dest, c.After, 0600|c.Mode&0100); err != nil {
			return nil, err
		}
	}
	return run(dir)
}
