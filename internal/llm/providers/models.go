package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

// Listing is what one provider serves.
type Listing struct {
	Provider string
	// Reason says where the credentials come from, or that it is a local
	// server.
	Reason string
	Models []llm.ModelInfo
	// Err is set when the provider did not list its models; Models then
	// holds the ones this build knows, if any.
	Err error
}

// AvailableModels lists the models of every provider with credentials and
// of every local server that answers (Ollama, LM Studio, vLLM), in
// parallel, and remembers their metadata for LookupModel. Nothing is
// preferred: the user chooses.
func AvailableModels(ctx context.Context, cfg *config.Config) []Listing {
	var cands []Available
	for _, a := range Detect(cfg) {
		r, err := Resolve(cfg, a.ID)
		if err != nil || r.Type == "mock" {
			continue
		}
		if a.Ready || r.Local {
			cands = append(cands, a)
		}
	}
	out := make([]Listing, len(cands))
	var wg sync.WaitGroup
	for i, a := range cands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = listOne(ctx, cfg, a)
		}()
	}
	wg.Wait()
	var kept []Listing
	for _, l := range out {
		r, _ := Resolve(cfg, l.Provider)
		if r.Local && len(l.Models) == 0 {
			continue // no server running
		}
		llm.RememberModels(l.Models)
		kept = append(kept, l)
	}
	return kept
}

func listOne(ctx context.Context, cfg *config.Config, a Available) Listing {
	l := Listing{Provider: a.ID, Reason: a.Reason}
	timeout := 12 * time.Second
	r, _ := Resolve(cfg, a.ID)
	if r.Local {
		timeout, l.Reason = 2*time.Second, "local server"
	}
	lctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	known := llm.KnownModels(a.ID)
	// Model ids configured for the provider count as known: some servers
	// do not list their models.
	if pc, ok := cfg.Providers[a.ID]; ok {
		for _, id := range pc.Models {
			known = append(known, llm.LookupModel(a.ID, id))
		}
	}
	p, err := Build(cfg, a.ID)
	if err != nil {
		l.Models, l.Err = known, err
		return l
	}
	lister, ok := p.(interface {
		Models(context.Context) ([]llm.ModelInfo, error)
	})
	if !ok {
		l.Models = known
		return l
	}
	listed, err := lister.Models(lctx)
	if err != nil || len(listed) == 0 {
		l.Models, l.Err = known, err
		return l
	}
	// What this build knows (prices, effort levels) wins over a listing.
	byID := map[string]llm.ModelInfo{}
	for _, m := range known {
		byID[m.ID] = m
	}
	seen := map[string]bool{}
	for i, m := range listed {
		if k, ok := byID[m.ID]; ok {
			listed[i] = k
		}
		seen[m.ID] = true
	}
	for _, k := range known {
		if !seen[k.ID] {
			listed = append(listed, k)
		}
	}
	l.Models = listed
	return l
}

// NoModelError explains that no model is chosen and names the models the
// keys and local servers found offer.
func NoModelError(ctx context.Context, cfg *config.Config) error {
	var keys []string
	for _, l := range AvailableModels(ctx, cfg) {
		for _, m := range l.Models {
			keys = append(keys, m.Key())
		}
	}
	if len(keys) == 0 {
		return errors.New("no model chosen, and no provider has a key: set one (for example ANTHROPIC_API_KEY, OPENAI_API_KEY, OPENROUTER_API_KEY or DEEPSEEK_API_KEY) or start a local server (Ollama, LM Studio), then choose a model with --model provider/model or `model` in " +
			config.UserConfigHint() + ", e.g. model = \"ollama/<name>\" for a local model; terrafy doctor lists what it finds")
	}
	more := ""
	if len(keys) > 8 {
		more = fmt.Sprintf(" and %d more", len(keys)-8)
		keys = keys[:8]
	}
	return fmt.Errorf("no model chosen: pass --model provider/model or set `model` in %s. Available with the keys and servers found: %s%s (terrafy models lists all)",
		config.UserConfigHint(), strings.Join(keys, ", "), more)
}

// modelCache is the file that keeps listed models between runs, so the
// context window of a model this build does not know is right from the
// start.
func modelCache(home string) string { return filepath.Join(home, "cache", "models.json") }

type cachedModel struct {
	Provider      string  `json:"provider"`
	ID            string  `json:"id"`
	Name          string  `json:"name,omitempty"`
	ContextWindow int     `json:"context_window,omitempty"`
	MaxOutput     int     `json:"max_output,omitempty"`
	InputPrice    float64 `json:"input_price,omitempty"`
	OutputPrice   float64 `json:"output_price,omitempty"`
	PriceKnown    bool    `json:"price_known,omitempty"`
}

// SaveModelCache stores the listed models; providers that did not answer
// keep what was stored for them before.
func SaveModelCache(home string, listings []Listing) error {
	if home == "" {
		return nil
	}
	fresh := map[string]bool{}
	var all []cachedModel
	for _, l := range listings {
		if l.Err != nil {
			continue
		}
		fresh[l.Provider] = true
		for _, m := range l.Models {
			all = append(all, cachedModel{m.Provider, m.ID, m.Name, m.ContextWindow, m.MaxOutput, m.InputPrice, m.OutputPrice, m.PriceKnown})
		}
	}
	for _, m := range readModelCache(home) {
		if !fresh[m.Provider] {
			all = append(all, m)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Provider != all[j].Provider {
			return all[i].Provider < all[j].Provider
		}
		return all[i].ID < all[j].ID
	})
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(modelCache(home)), 0o755); err != nil {
		return err
	}
	return os.WriteFile(modelCache(home), data, 0o644)
}

// LoadModelCache makes the stored models known to LookupModel.
func LoadModelCache(home string) {
	var models []llm.ModelInfo
	for _, m := range readModelCache(home) {
		models = append(models, llm.ModelInfo{Provider: m.Provider, ID: m.ID, Name: m.Name, ContextWindow: m.ContextWindow,
			MaxOutput: m.MaxOutput, InputPrice: m.InputPrice, OutputPrice: m.OutputPrice, PriceKnown: m.PriceKnown})
	}
	llm.RememberModels(models)
}

func readModelCache(home string) []cachedModel {
	if home == "" {
		return nil
	}
	data, err := os.ReadFile(modelCache(home))
	if err != nil {
		return nil
	}
	var all []cachedModel
	if json.Unmarshal(data, &all) != nil {
		return nil
	}
	return all
}
