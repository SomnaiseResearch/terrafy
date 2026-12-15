package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
)

// trustFile stores which project roots the user trusts.
type trustFile struct {
	Projects map[string]trustEntry `json:"projects"`
}

type trustEntry struct {
	Trusted bool      `json:"trusted"`
	At      time.Time `json:"at"`
}

func trustPath(home string) string { return filepath.Join(home, "trust.json") }

func readTrust(home string) trustFile {
	tf := trustFile{Projects: map[string]trustEntry{}}
	data, err := os.ReadFile(trustPath(home))
	if err != nil {
		return tf
	}
	_ = json.Unmarshal(data, &tf)
	if tf.Projects == nil {
		tf.Projects = map[string]trustEntry{}
	}
	return tf
}

// IsTrusted reports whether the user trusted the project root.
func IsTrusted(home, root string) bool {
	abs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	return readTrust(home).Projects[abs].Trusted
}

// SetTrusted records the user's trust decision for a project root.
func SetTrusted(home, root string, trusted bool) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	tf := readTrust(home)
	tf.Projects[abs] = trustEntry{Trusted: trusted, At: time.Now().UTC()}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(tf, "", "  ")
	if err != nil {
		return err
	}
	tmp := trustPath(home) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, trustPath(home))
}

// HasProjectConfig reports whether the project root carries a config directory.
func HasProjectConfig(root string) bool {
	_, err := os.Stat(filepath.Join(root, brand.ProjectDirName, "config.toml"))
	return !errors.Is(err, fs.ErrNotExist)
}
