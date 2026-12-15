package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// UserConfigPath is the user's own configuration file.
func UserConfigPath(home string) string { return filepath.Join(home, "config.toml") }

// UserConfigHint names the user's configuration file in hints: below ~
// when it is in the home directory, else (TERRAFY_HOME) its real path.
func UserConfigHint() string {
	p := UserConfigPath(HomeDir())
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// CredentialsPath holds the API keys entered in the interface. Only the
// user can read it, and it is a protected path the agent cannot read.
func CredentialsPath(home string) string { return filepath.Join(home, "credentials.toml") }

// SetUserValue sets a dotted key (permissions.mode) in the user's config
// file, or removes it when value is nil, and writes the file back.
// Comments in the file are not kept.
func SetUserValue(home, key string, value any) error {
	return updateTOML(UserConfigPath(home), func(m map[string]any) {
		parts := strings.Split(key, ".")
		path := []map[string]any{m}
		cur := m
		for _, p := range parts[:len(parts)-1] {
			next, ok := cur[p].(map[string]any)
			if !ok {
				next = map[string]any{}
				cur[p] = next
			}
			cur = next
			path = append(path, cur)
		}
		last := parts[len(parts)-1]
		if value != nil {
			cur[last] = value
			return
		}
		delete(cur, last)
		// Tables the removal left empty go too: no bare [cloud.aws].
		for i := len(path) - 1; i > 0 && len(path[i]) == 0; i-- {
			delete(path[i-1], parts[i-1])
		}
	})
}

// SaveAPIKey stores a provider's API key in the credentials file; an empty
// key removes it.
func SaveAPIKey(home, provider, key string) error {
	return updateTOML(CredentialsPath(home), func(m map[string]any) {
		if strings.TrimSpace(key) == "" {
			delete(m, provider)
			return
		}
		m[provider] = strings.TrimSpace(key)
	})
}

// APIKeys returns the stored API keys by provider.
func APIKeys(home string) map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(CredentialsPath(home))
	if err != nil {
		return out
	}
	var m map[string]any
	if toml.Unmarshal(data, &m) != nil {
		return out
	}
	for k, v := range m {
		if s, ok := v.(string); ok && s != "" {
			out[k] = s
		}
	}
	return out
}

// updateTOML reads a TOML file into a map, lets change edit it and writes
// it back atomically, readable by the user only.
func updateTOML(path string, change func(map[string]any)) error {
	m := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if err := toml.Unmarshal(data, &m); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	change(m)
	data, err := toml.Marshal(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
