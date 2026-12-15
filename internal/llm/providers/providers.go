// Package providers builds model providers from configuration.
package providers

import (
	"errors"
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"os"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/llm/anthropic"
	"github.com/SomnaiseResearch/terrafy/internal/llm/mock"
	"github.com/SomnaiseResearch/terrafy/internal/llm/openai"
)

// Resolved is a provider config after presets and user settings are merged.
type Resolved struct {
	ID              string
	Type            string
	BaseURL         string
	APIKeyEnv       string
	APIKey          string
	Headers         map[string]string
	MaxTokensField  string
	ReasoningEffort bool
	ReplayReasoning bool
	Fallbacks       bool
	Local           bool
	DefaultModel    string
	Models          []string
	// Stored is true when the key comes from the credentials file.
	Stored bool
}

// Resolve merges the preset of id (if any) with the user's settings.
func Resolve(cfg *config.Config, id string) (Resolved, error) {
	r := Resolved{ID: id, Fallbacks: true}
	preset, hasPreset := llm.Presets[id]
	if hasPreset {
		r.Type = preset.Type
		r.BaseURL = preset.BaseURL
		r.APIKeyEnv = preset.APIKeyEnv
		r.MaxTokensField = preset.MaxTokensField
		r.ReasoningEffort = preset.ReasoningEffort
		r.ReplayReasoning = preset.ReplayReasoning
		r.Local = preset.Local
		r.DefaultModel = preset.DefaultModel
	}
	user, hasUser := cfg.Providers[id]
	if !hasPreset && !hasUser {
		return r, fmt.Errorf("unknown provider %q: add [providers.%s] to the config or use one of %s", id, id, strings.Join(llm.PresetIDs(), ", "))
	}
	if hasUser {
		if user.Type != "" {
			r.Type = user.Type
		}
		if user.BaseURL != "" {
			r.BaseURL = user.BaseURL
		}
		if user.APIKeyEnv != "" {
			r.APIKeyEnv = user.APIKeyEnv
		}
		r.APIKey = user.APIKey
		r.Headers = user.Headers
		if user.MaxTokensField != "" {
			r.MaxTokensField = user.MaxTokensField
		}
		r.ReasoningEffort = r.ReasoningEffort || user.ReasoningEffort
		r.ReplayReasoning = r.ReplayReasoning || user.ReplayReasoning
		if user.Fallbacks != nil {
			r.Fallbacks = *user.Fallbacks
		}
		r.Models = user.Models
	}
	if r.Type == "" {
		r.Type = "openai"
	}
	if r.APIKey == "" && r.APIKeyEnv != "" {
		r.APIKey = os.Getenv(r.APIKeyEnv)
	}
	if r.APIKey == "" {
		r.APIKey = cfg.StoredKeys[id]
		r.Stored = r.APIKey != ""
	}
	return r, nil
}

// Build creates the provider for id.
func Build(cfg *config.Config, id string) (llm.Provider, error) {
	r, err := Resolve(cfg, id)
	if err != nil {
		return nil, err
	}
	switch r.Type {
	case "anthropic":
		return anthropic.New(anthropic.Options{ID: r.ID, APIKey: r.APIKey, BaseURL: r.BaseURL, Headers: r.Headers, Fallbacks: r.Fallbacks}), nil
	case "openai":
		if r.BaseURL == "" {
			return nil, fmt.Errorf("provider %s needs base_url", id)
		}
		if r.APIKey == "" && !r.Local {
			return nil, fmt.Errorf("provider %s: %w (set %s)", id, llm.ErrNoCredentials, r.APIKeyEnv)
		}
		return openai.New(openai.Options{
			ID:              r.ID,
			BaseURL:         r.BaseURL,
			APIKey:          r.APIKey,
			Headers:         r.Headers,
			MaxTokensField:  r.MaxTokensField,
			ReasoningEffort: r.ReasoningEffort,
			ReplayReasoning: r.ReplayReasoning,
		}), nil
	case "mock":
		if path := os.Getenv(brand.EnvVar("MOCK_SCRIPT")); path != "" {
			return mock.FromFile(path)
		}
		return mock.New(), nil
	}
	return nil, fmt.Errorf("provider %s: unsupported type %q", id, r.Type)
}

// Available reports which providers have credentials (or need none).
type Available struct {
	ID     string
	Ready  bool
	Reason string
}

// Detect lists providers and whether they can be used right now.
func Detect(cfg *config.Config) []Available {
	ids := map[string]bool{}
	for id := range llm.Presets {
		ids[id] = true
	}
	for id := range cfg.Providers {
		ids[id] = true
	}
	var out []Available
	for id := range ids {
		if id == "mock" {
			continue
		}
		r, err := Resolve(cfg, id)
		if err != nil {
			continue
		}
		a := Available{ID: id}
		switch {
		case r.Local:
			a.Ready, a.Reason = false, "local server, checked on use"
		case r.APIKey != "":
			a.Ready, a.Reason = true, "key from "+keySource(r)
		case r.Type == "anthropic" && anthropicProfileExists():
			a.Ready, a.Reason = true, "profile from `ant auth login`"
		default:
			a.Reason = "set " + r.APIKeyEnv
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func keySource(r Resolved) string {
	if r.APIKeyEnv != "" && os.Getenv(r.APIKeyEnv) != "" {
		return r.APIKeyEnv
	}
	if r.Stored {
		return "the key saved in " + brand.Name
	}
	return "config"
}

func anthropicProfileExists() bool {
	if os.Getenv("ANTHROPIC_AUTH_TOKEN") != "" {
		return true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	_, err = os.Stat(home + "/.config/anthropic")
	return err == nil
}

// DefaultModel picks a model when the user configured none: the first
// provider with credentials, in a fixed preference order.
func DefaultModel(cfg *config.Config) (string, error) {
	if cfg.Model != "" {
		return cfg.Model, nil
	}
	order := []string{"anthropic", "openai", "deepseek", "openrouter", "gemini", "mistral"}
	avail := map[string]bool{}
	for _, a := range Detect(cfg) {
		avail[a.ID] = a.Ready
	}
	for _, id := range order {
		if !avail[id] {
			continue
		}
		p := llm.Presets[id]
		if p.DefaultModel != "" {
			return id + "/" + p.DefaultModel, nil
		}
	}
	return "", errors.New("no model configured: set ANTHROPIC_API_KEY (or another provider key), or set `model` in ~/" + brand.HomeDirName +
		"/config.toml, e.g. model = \"deepseek/deepseek-flash\", or model = \"ollama/<name>\" for a local model; terrafy doctor lists what it finds")
}
