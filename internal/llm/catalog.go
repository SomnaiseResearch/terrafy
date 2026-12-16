package llm

import (
	"sort"
	"strings"
	"sync"
)

// ModelInfo is static metadata about a model. Prices are USD per million tokens.
type ModelInfo struct {
	Provider        string
	ID              string
	Name            string
	ContextWindow   int
	MaxOutput       int
	InputPrice      float64
	OutputPrice     float64
	CacheReadPrice  float64
	CacheWritePrice float64
	// Reasoning is true when the model supports reasoning effort.
	Reasoning bool
	// EffortLevels lists the accepted effort values; empty means none.
	EffortLevels []string
	// Fallbacks is true when the provider supports server-side refusal fallbacks.
	Fallbacks bool
	// PriceKnown is false for models whose prices are not shipped.
	PriceKnown bool
}

// Key returns "provider/id".
func (m ModelInfo) Key() string { return m.Provider + "/" + m.ID }

var allEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// anthropicModels lists Claude models with prices as published by Anthropic
// (table cached 2026-11-03). Cache read prices are set only where Anthropic
// states them; otherwise Cost applies the usual 0.1x input rule. Cache writes
// cost 1.25x input for the 5 minute TTL.
var anthropicModels = []ModelInfo{
	{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 4, OutputPrice: 20, CacheReadPrice: 0.20, Reasoning: true, EffortLevels: allEfforts, Fallbacks: true},
	{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 2, OutputPrice: 10, CacheReadPrice: 0.10, Reasoning: true, EffortLevels: allEfforts, Fallbacks: true},
	{ID: "claude-haiku-5-5", Name: "Claude Haiku 5.5", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 0.10, OutputPrice: 0.50, Reasoning: true, EffortLevels: allEfforts},
	{ID: "claude-fable-5-2", Name: "Claude Fable 5.2", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 8, OutputPrice: 40, CacheReadPrice: 0.20, Reasoning: true, EffortLevels: allEfforts, Fallbacks: true},
	{ID: "claude-fable-5-1", Name: "Claude Fable 5.1", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 10, OutputPrice: 50, Reasoning: true, EffortLevels: allEfforts, Fallbacks: true},
	{ID: "claude-opus-5", Name: "Claude Opus 5", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 5, OutputPrice: 25, Reasoning: true, EffortLevels: allEfforts, Fallbacks: true},
	{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 2, OutputPrice: 10, Reasoning: true, EffortLevels: allEfforts},
	{ID: "claude-opus-4-8", Name: "Claude Opus 4.8", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 5, OutputPrice: 25, Reasoning: true, EffortLevels: allEfforts},
	{ID: "claude-opus-4-7", Name: "Claude Opus 4.7", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 5, OutputPrice: 25, Reasoning: true, EffortLevels: allEfforts},
	{ID: "claude-opus-4-6", Name: "Claude Opus 4.6", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 5, OutputPrice: 25, Reasoning: true, EffortLevels: []string{"low", "medium", "high", "max"}},
	{ID: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6", ContextWindow: 1_000_000, MaxOutput: 128_000, InputPrice: 3, OutputPrice: 15, Reasoning: true, EffortLevels: []string{"low", "medium", "high", "max"}},
	{ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", ContextWindow: 200_000, MaxOutput: 64_000, InputPrice: 1, OutputPrice: 5, CacheReadPrice: 0.10},
}

// deepseekModels as reported by GET https://api.deepseek.com/models
// (checked 2026-12-14). Prices are not shipped.
var deepseekModels = []ModelInfo{
	{ID: "deepseek-flash", Name: "DeepSeek V4.1 Flash", ContextWindow: 1_048_576, MaxOutput: 393_216, Reasoning: true, EffortLevels: []string{"low", "high", "max"}},
	{ID: "deepseek-v4-pro", Name: "DeepSeek V4 Pro", ContextWindow: 1_048_576, MaxOutput: 393_216, Reasoning: true, EffortLevels: []string{"low", "high", "max"}},
}

// ProviderPreset is a built-in provider configuration.
type ProviderPreset struct {
	ID              string
	Type            string // "anthropic" or "openai"
	BaseURL         string
	APIKeyEnv       string
	MaxTokensField  string
	ReasoningEffort bool
	ReplayReasoning bool
	Local           bool
	// DefaultModel is used when the provider is named without a model. Only
	// the scripted test provider has one: Terrafy has no default model, the
	// user chooses.
	DefaultModel string
}

// Presets are the providers known out of the box. Any other endpoint
// that speaks the Anthropic Messages or OpenAI Chat Completions protocol can
// be added in the config file.
var Presets = map[string]ProviderPreset{
	"anthropic":   {ID: "anthropic", Type: "anthropic", APIKeyEnv: "ANTHROPIC_API_KEY"},
	"openai":      {ID: "openai", Type: "openai", BaseURL: "https://api.openai.com/v1", APIKeyEnv: "OPENAI_API_KEY", MaxTokensField: "max_completion_tokens", ReasoningEffort: true},
	"deepseek":    {ID: "deepseek", Type: "openai", BaseURL: "https://api.deepseek.com/v1", APIKeyEnv: "DEEPSEEK_API_KEY", ReasoningEffort: true, ReplayReasoning: true},
	"openrouter":  {ID: "openrouter", Type: "openai", BaseURL: "https://openrouter.ai/api/v1", APIKeyEnv: "OPENROUTER_API_KEY"},
	"gemini":      {ID: "gemini", Type: "openai", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", APIKeyEnv: "GEMINI_API_KEY"},
	"mistral":     {ID: "mistral", Type: "openai", BaseURL: "https://api.mistral.ai/v1", APIKeyEnv: "MISTRAL_API_KEY"},
	"groq":        {ID: "groq", Type: "openai", BaseURL: "https://api.groq.com/openai/v1", APIKeyEnv: "GROQ_API_KEY"},
	"xai":         {ID: "xai", Type: "openai", BaseURL: "https://api.x.ai/v1", APIKeyEnv: "XAI_API_KEY"},
	"together":    {ID: "together", Type: "openai", BaseURL: "https://api.together.xyz/v1", APIKeyEnv: "TOGETHER_API_KEY"},
	"fireworks":   {ID: "fireworks", Type: "openai", BaseURL: "https://api.fireworks.ai/inference/v1", APIKeyEnv: "FIREWORKS_API_KEY"},
	"cerebras":    {ID: "cerebras", Type: "openai", BaseURL: "https://api.cerebras.ai/v1", APIKeyEnv: "CEREBRAS_API_KEY"},
	"moonshot":    {ID: "moonshot", Type: "openai", BaseURL: "https://api.moonshot.ai/v1", APIKeyEnv: "MOONSHOT_API_KEY"},
	"zai":         {ID: "zai", Type: "openai", BaseURL: "https://api.z.ai/api/paas/v4", APIKeyEnv: "ZAI_API_KEY"},
	"qwen":        {ID: "qwen", Type: "openai", BaseURL: "https://dashscope-intl.aliyuncs.com/compatible-mode/v1", APIKeyEnv: "DASHSCOPE_API_KEY"},
	"minimax":     {ID: "minimax", Type: "openai", BaseURL: "https://api.minimax.io/v1", APIKeyEnv: "MINIMAX_API_KEY"},
	"huggingface": {ID: "huggingface", Type: "openai", BaseURL: "https://router.huggingface.co/v1", APIKeyEnv: "HF_TOKEN"},
	"deepinfra":   {ID: "deepinfra", Type: "openai", BaseURL: "https://api.deepinfra.com/v1/openai", APIKeyEnv: "DEEPINFRA_API_KEY"},
	"sambanova":   {ID: "sambanova", Type: "openai", BaseURL: "https://api.sambanova.ai/v1", APIKeyEnv: "SAMBANOVA_API_KEY"},
	"vercel":      {ID: "vercel", Type: "openai", BaseURL: "https://ai-gateway.vercel.sh/v1", APIKeyEnv: "AI_GATEWAY_API_KEY"},
	"nvidia":      {ID: "nvidia", Type: "openai", BaseURL: "https://integrate.api.nvidia.com/v1", APIKeyEnv: "NVIDIA_API_KEY"},
	"ollama":      {ID: "ollama", Type: "openai", BaseURL: "http://localhost:11434/v1", Local: true},
	"lmstudio":    {ID: "lmstudio", Type: "openai", BaseURL: "http://localhost:1234/v1", Local: true},
	"vllm":        {ID: "vllm", Type: "openai", BaseURL: "http://localhost:8000/v1", Local: true},
	"mock":        {ID: "mock", Type: "mock", Local: true, DefaultModel: "scripted"},
}

// PresetIDs returns the preset names in a stable order.
func PresetIDs() []string {
	ids := make([]string, 0, len(Presets))
	for id := range Presets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// listed holds what providers said about their models when they were
// listed (context window, output limit, prices): it is better than the
// defaults for models this build does not know.
var (
	listedMu sync.RWMutex
	listed   = map[string]ModelInfo{}
)

// RememberModels keeps metadata of listed models for LookupModel.
func RememberModels(models []ModelInfo) {
	listedMu.Lock()
	defer listedMu.Unlock()
	for _, m := range models {
		if m.Provider != "" && m.ID != "" {
			listed[m.Key()] = m
		}
	}
}

// Listed returns the remembered models of a provider, sorted by id.
func Listed(provider string) []ModelInfo {
	listedMu.RLock()
	defer listedMu.RUnlock()
	var out []ModelInfo
	for _, m := range listed {
		if m.Provider == provider {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// LookupModel returns metadata for "provider/model". Unknown models get
// what their provider said when it listed them, else conservative
// defaults, so the agent works with any model id.
func LookupModel(provider, id string) ModelInfo {
	if provider == "anthropic" {
		for _, m := range anthropicModels {
			if m.ID == id {
				m.Provider = provider
				m.PriceKnown = true
				if m.CacheWritePrice == 0 {
					m.CacheWritePrice = m.InputPrice * 1.25
				}
				return m
			}
		}
	}
	if provider == "deepseek" {
		for _, m := range deepseekModels {
			if m.ID == id {
				m.Provider = provider
				return m
			}
		}
	}
	info := ModelInfo{
		Provider:      provider,
		ID:            id,
		Name:          id,
		ContextWindow: 128_000,
		MaxOutput:     16_000,
	}
	if provider == "anthropic" {
		// A newer Claude model than this build knows: assume the current family.
		info.ContextWindow = 1_000_000
		info.MaxOutput = 64_000
		info.Reasoning = true
		info.EffortLevels = allEfforts
	}
	if p, ok := Presets[provider]; ok && p.ReasoningEffort {
		info.Reasoning = true
		info.EffortLevels = []string{"low", "medium", "high"}
	}
	listedMu.RLock()
	l, ok := listed[provider+"/"+id]
	listedMu.RUnlock()
	if ok {
		if l.Name != "" {
			info.Name = l.Name
		}
		if l.ContextWindow > 0 {
			info.ContextWindow = l.ContextWindow
		}
		if l.MaxOutput > 0 {
			info.MaxOutput = l.MaxOutput
		}
		if l.PriceKnown {
			info.InputPrice, info.OutputPrice, info.PriceKnown = l.InputPrice, l.OutputPrice, true
		}
	}
	return info
}

// AnthropicModels returns the known Claude models.
func AnthropicModels() []ModelInfo {
	out := make([]ModelInfo, len(anthropicModels))
	for i, m := range anthropicModels {
		m.Provider = "anthropic"
		m.PriceKnown = true
		out[i] = m
	}
	return out
}

// KnownModels returns the models this build knows for a provider, with the
// provider set; other providers list their own.
func KnownModels(provider string) []ModelInfo {
	switch provider {
	case "anthropic":
		return AnthropicModels()
	case "deepseek":
		out := make([]ModelInfo, len(deepseekModels))
		for i, m := range deepseekModels {
			m.Provider = provider
			out[i] = m
		}
		return out
	}
	return nil
}

// SplitModel splits "provider/model" into its parts. A bare model id is
// assigned to a provider by its name.
func SplitModel(s string) (provider, model string) {
	if i := strings.Index(s, "/"); i > 0 {
		p := s[:i]
		if _, ok := Presets[p]; ok {
			return p, s[i+1:]
		}
		// Custom providers are allowed too: the first segment is the provider.
		return p, s[i+1:]
	}
	switch {
	case strings.HasPrefix(s, "claude-"):
		return "anthropic", s
	case strings.HasPrefix(s, "deepseek-"):
		return "deepseek", s
	case strings.HasPrefix(s, "gpt-"), strings.HasPrefix(s, "o1"), strings.HasPrefix(s, "o3"), strings.HasPrefix(s, "o4"):
		return "openai", s
	case strings.HasPrefix(s, "gemini-"):
		return "gemini", s
	}
	return "", s
}

// Cost returns the USD cost of usage for a model.
func Cost(m ModelInfo, u Usage) float64 {
	write := m.CacheWritePrice
	if write == 0 {
		write = m.InputPrice * 1.25
	}
	read := m.CacheReadPrice
	if read == 0 {
		read = m.InputPrice * 0.1
	}
	return (float64(u.InputTokens)*m.InputPrice +
		float64(u.OutputTokens)*m.OutputPrice +
		float64(u.CacheReadTokens)*read +
		float64(u.CacheWriteTokens)*write) / 1_000_000
}

// ClampEffort maps an effort to the closest level the model accepts.
func ClampEffort(m ModelInfo, effort string) string {
	if effort == "" || len(m.EffortLevels) == 0 {
		return ""
	}
	for _, e := range m.EffortLevels {
		if e == effort {
			return effort
		}
	}
	order := map[string]int{"low": 0, "medium": 1, "high": 2, "xhigh": 3, "max": 4}
	want, ok := order[effort]
	if !ok {
		return ""
	}
	best, bestDist := "", 99
	for _, e := range m.EffortLevels {
		d := order[e] - want
		if d < 0 {
			d = -d + 1 // prefer rounding up to keep quality
		}
		if d < bestDist {
			best, bestDist = e, d
		}
	}
	return best
}
