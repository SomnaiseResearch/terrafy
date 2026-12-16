package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/llm/openai"
	"github.com/SomnaiseResearch/terrafy/internal/llm/providers"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

// errLeave ends the start without a session (the user chose to exit).
var errLeave = errors.New("left at the start screen")

// startup runs the screens before a session, as full screens: the trust
// question for a folder the user has not trusted yet, and the setup of a
// model when none can be used. Opening Terrafy is then only "cd somewhere,
// terrafy, enter".
func startup(ctx context.Context, opts app.Options) (app.Options, error) {
	cwd := opts.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	loaded, err := config.Load(config.Options{Cwd: cwd, TrustProject: opts.Trust})
	if err != nil {
		return opts, err
	}
	home, root := loaded.HomeDir, loaded.ProjectRoot
	if !opts.Trust && !config.IsTrusted(home, root) {
		userHome, _ := os.UserHomeDir()
		isHome := filepath.Clean(root) == filepath.Clean(userHome)
		ok, err := askTrust(ctx, root, isHome)
		if err != nil {
			return opts, err
		}
		if !ok {
			return opts, errLeave
		}
		if isHome {
			opts.Trust = true // for this session only
		} else if err := config.SetTrusted(home, root, true); err != nil {
			return opts, err
		}
	}
	model := opts.Model
	if model == "" {
		model = loaded.Config.Model
	}
	if model == "" {
		// No default model: the user chooses from what the keys and
		// local servers offer, once; the choice is saved.
		key, err := chooseModel(ctx, home, loaded.Config)
		if err != nil {
			return opts, err
		}
		opts.Model = key
		return opts, nil
	}
	return opts, askMissingKey(ctx, home, loaded.Config, model)
}

// setupAnother is the choice that leads to the provider and key setup.
const setupAnother = "\x00setup"

// chooseModel offers every model of the providers that have a key and of
// the local servers that run, and saves the one chosen. Without any, or
// on request, it sets up a provider first.
func chooseModel(ctx context.Context, home string, cfg *config.Config) (string, error) {
	fmt.Fprintln(os.Stderr, "Looking for the models your keys and local servers offer...")
	listings := providers.AvailableModels(ctx, cfg)
	_ = providers.SaveModelCache(home, listings)
	var opts []pickOption
	for _, l := range listings {
		for _, m := range l.Models {
			opts = append(opts, pickOption{label: m.Key(), value: m.Key()})
		}
	}
	if len(opts) == 0 {
		return setupModel(ctx, home, cfg)
	}
	opts = append(opts, pickOption{label: "Another provider or key", value: setupAnother})
	for {
		p := newPicker("Welcome to "+brand.Name, "", []string{
			"Choose the model " + brand.Name + " works with. Every model that can call tools works: these are the ones your keys and local servers offer. Type to filter.",
			"The choice is saved; /model switches at any time.",
		}, opts)
		p.filterable = true
		v, err := runPicker(ctx, p)
		if err != nil {
			return "", err
		}
		if v == setupAnother {
			key, err := setupModel(ctx, home, cfg)
			if errors.Is(err, errBack) {
				continue
			}
			return key, err
		}
		if err := config.SetUserValue(home, "model", v); err != nil {
			return "", err
		}
		return v, nil
	}
}

// askMissingKey asks for the API key when the model's provider has none,
// for example when the key screen was left during setup; without it the
// first prompt fails.
func askMissingKey(ctx context.Context, home string, cfg *config.Config, model string) error {
	provider, _, ok := strings.Cut(model, "/")
	if !ok {
		return nil
	}
	if _, err := providers.Build(cfg, provider); !errors.Is(err, llm.ErrNoCredentials) {
		return nil
	}
	key, err := runSecret(ctx, &secretInput{
		title: "API key for " + provider,
		url:   keyURLOf(provider),
		note:  "The model is " + model + ", but no key for " + provider + " is saved.",
		esc:   "start without a key (/settings takes it later)",
	})
	if errors.Is(err, errBack) {
		return nil
	}
	if err != nil {
		return err
	}
	return config.SaveAPIKey(home, provider, key)
}

// keyURLOf is where a provider's API keys are made.
func keyURLOf(provider string) string {
	for _, c := range providerChoices {
		if c.id == provider {
			return c.keyURL
		}
	}
	return ""
}

// askTrust is the trust question: may Terrafy read, edit and run files in
// this folder?
func askTrust(ctx context.Context, root string, isHome bool) (bool, error) {
	text := []string{
		"Quick safety check: is this a project you created or one you trust, like your own code, a well-known open source project, or work from your team? If not, look at what is in this folder first.",
	}
	note := brand.Name + " will be able to read, edit and run files here, and to run Terraform."
	if isHome {
		note += " This is your home folder, so Yes lasts for this session only."
	}
	text = append(text, note)
	p := newPicker("Accessing workspace:", displayRoot(root), text, []pickOption{
		{label: "Yes, I trust this folder", value: "yes"},
		{label: "No, exit", value: "no"},
	})
	v, err := runPicker(ctx, p)
	return v == "yes", err
}

func displayRoot(root string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(root, home) {
		return "~" + strings.TrimPrefix(root, home)
	}
	return root
}

// providerChoices are the providers the setup offers, with where to get a
// key.
var providerChoices = []struct{ id, name, keyURL string }{
	{"anthropic", "Anthropic (Claude)", "https://console.anthropic.com/settings/keys"},
	{"openai", "OpenAI", "https://platform.openai.com/api-keys"},
	{"deepseek", "DeepSeek", "https://platform.deepseek.com/api_keys"},
	{"gemini", "Google Gemini", "https://aistudio.google.com/apikey"},
	{"openrouter", "OpenRouter (many models, one key)", "https://openrouter.ai/keys"},
	{"mistral", "Mistral", "https://console.mistral.ai/api-keys"},
	{"groq", "Groq", "https://console.groq.com/keys"},
	{"xai", "xAI (Grok)", "https://console.x.ai"},
	{"ollama", "Ollama (local models, no key)", ""},
	{"lmstudio", "LM Studio (local models, no key)", ""},
	{"vllm", "vLLM (local server, no key)", ""},
	{"together", "Together AI", "https://api.together.xyz/settings/api-keys"},
	{"fireworks", "Fireworks AI", "https://fireworks.ai/account/api-keys"},
	{"cerebras", "Cerebras", "https://cloud.cerebras.ai"},
	{"moonshot", "Moonshot AI (Kimi)", "https://platform.moonshot.ai"},
	{"zai", "Z.ai (GLM)", "https://z.ai/manage-apikey/apikey-list"},
	{"qwen", "Alibaba Cloud Model Studio (Qwen)", "https://modelstudio.console.alibabacloud.com"},
	{"minimax", "MiniMax", "https://platform.minimax.io"},
	{"huggingface", "Hugging Face Inference Providers", "https://huggingface.co/settings/tokens"},
	{"deepinfra", "DeepInfra", "https://deepinfra.com/dash/api_keys"},
	{"sambanova", "SambaNova", "https://cloud.sambanova.ai"},
	{"vercel", "Vercel AI Gateway", "https://vercel.com/ai-gateway"},
	{"nvidia", "NVIDIA (build.nvidia.com)", "https://build.nvidia.com"},
}

// setupModel lets the user pick a provider, enter its key and pick a model,
// saves them, and returns the model as provider/model.
func setupModel(ctx context.Context, home string, cfg *config.Config) (string, error) {
	var opts []pickOption
	for _, c := range providerChoices {
		opts = append(opts, pickOption{label: c.name, value: c.id})
	}
	for {
		provider, err := runPicker(ctx, newPicker("Welcome to "+brand.Name, "",
			[]string{"Choose the model provider " + brand.Name + " should use. You can change it any time with /settings."}, opts))
		if err != nil {
			return "", err
		}
		if !llm.Presets[provider].Local {
			key, err := runSecret(ctx, &secretInput{title: "API key for " + provider, url: keyURLOf(provider)})
			if errors.Is(err, errBack) {
				continue
			}
			if err != nil {
				return "", err
			}
			if err := config.SaveAPIKey(home, provider, key); err != nil {
				return "", err
			}
			if cfg.StoredKeys == nil {
				cfg.StoredKeys = map[string]string{}
			}
			cfg.StoredKeys[provider] = key
		}
		model, err := pickModel(ctx, cfg, provider)
		if errors.Is(err, errBack) {
			continue
		}
		if err != nil {
			return "", err
		}
		full := provider + "/" + model
		if err := config.SetUserValue(home, "model", full); err != nil {
			return "", err
		}
		return full, nil
	}
}

// pickModel offers the provider's models: the known Claude models, or what
// the server lists; a model id can always be typed.
func pickModel(ctx context.Context, cfg *config.Config, provider string) (string, error) {
	var ids []string
	var note string
	if provider == "anthropic" {
		for _, m := range llm.AnthropicModels() {
			ids = append(ids, m.ID)
		}
	} else if p, err := providers.Build(cfg, provider); err == nil {
		if lister, ok := p.(*openai.Provider); ok {
			lctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			list, err := lister.ListModels(lctx)
			cancel()
			if err != nil {
				note = "The server did not list its models (" + oneLine(err.Error()) + "). Type a model id."
			}
			ids = list
		}
	}
	sort.Strings(ids)
	var opts []pickOption
	for _, id := range ids {
		opts = append(opts, pickOption{label: id, value: id})
	}
	text := []string{"Pick a model, or type to filter. Enter a model id that is not listed by typing it in full."}
	if note != "" {
		text = append(text, note)
	}
	if len(ids) == 0 && provider != "anthropic" && llm.Presets[provider].Local {
		text = append(text, "No models found. For Ollama, install one first, for example: ollama pull qwen3-coder")
	}
	p := newPicker("Model", provider, text, opts)
	p.filterable = true
	p.back = true
	return runPicker(ctx, p)
}

func without(list []string, s string) []string {
	var out []string
	for _, x := range list {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}

// errBack is returned when the user goes back a screen.
var errBack = errors.New("back")

type pickOption struct{ label, value string }

// picker is a full screen choice in the style of the trust question.
type picker struct {
	title, subject string
	text           []string
	options        []pickOption
	choice         int
	filterable     bool
	filter         string
	back           bool
	result         string
	err            error
	width, height  int
}

func newPicker(title, subject string, text []string, options []pickOption) *picker {
	return &picker{title: title, subject: subject, text: text, options: options}
}

func (p *picker) visible() []pickOption {
	if p.filter == "" {
		return p.options
	}
	var out []pickOption
	for _, o := range p.options {
		if strings.Contains(strings.ToLower(o.label), strings.ToLower(p.filter)) {
			out = append(out, o)
		}
	}
	return out
}

func (p *picker) Init() tea.Cmd { return nil }

func (p *picker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = msg.Width, msg.Height
	case tea.PasteMsg:
		if p.filterable {
			p.filter += pastedLine(msg.Content)
			p.choice = 0
		}
	case tea.KeyPressMsg:
		opts := p.visible()
		switch msg.String() {
		case "ctrl+c":
			p.err = errLeave
			return p, tea.Quit
		case "esc":
			if p.filterable && p.filter != "" {
				p.filter, p.choice = "", 0
				return p, nil
			}
			if p.back {
				p.err = errBack
			} else {
				p.err = errLeave
			}
			return p, tea.Quit
		case "up":
			if len(opts) > 0 {
				p.choice = (p.choice - 1 + len(opts)) % len(opts)
			}
		case "down", "tab":
			if len(opts) > 0 {
				p.choice = (p.choice + 1) % len(opts)
			}
		case "enter":
			switch {
			case len(opts) > 0:
				p.result = opts[min(p.choice, len(opts)-1)].value
			case p.filterable && strings.TrimSpace(p.filter) != "":
				p.result = strings.TrimSpace(p.filter)
			default:
				return p, nil
			}
			return p, tea.Quit
		case "backspace":
			if p.filterable && p.filter != "" {
				p.filter = p.filter[:len(p.filter)-1]
				p.choice = 0
			}
		default:
			if p.filterable && msg.Text != "" {
				p.filter += msg.Text
				p.choice = 0
			} else if !p.filterable && len(msg.Text) == 1 && msg.Text[0] >= '1' && msg.Text[0] <= '9' {
				if i := int(msg.Text[0] - '1'); i < len(opts) {
					p.choice = i
				}
			}
		}
	}
	return p, nil
}

func (p *picker) View() tea.View {
	t := ui.Current()
	w := max(p.width, 40)
	var b strings.Builder
	b.WriteString(t.Fg(t.Primary).Render(strings.Repeat("─", w)) + "\n")
	b.WriteString(t.Fg(t.Primary).Bold(true).Render(p.title) + "\n\n")
	if p.subject != "" {
		b.WriteString(t.Bold.Render(p.subject) + "\n\n")
	}
	for _, line := range p.text {
		b.WriteString(lipgloss.NewStyle().Width(w-2).Render(line) + "\n\n")
	}
	if p.filterable {
		b.WriteString(t.Faint.Render("Filter: ") + p.filter + "█\n\n")
	}
	opts := p.visible()
	start := 0
	if limit := max(p.height-14, 5); len(opts) > limit {
		start = max(0, min(p.choice-limit/2, len(opts)-limit))
		opts = opts[start:min(start+limit, len(opts))]
	}
	for i, o := range opts {
		if start+i == p.choice {
			b.WriteString(t.Fg(t.Primary).Render("❯ "+o.label) + "\n")
		} else {
			b.WriteString("  " + o.label + "\n")
		}
	}
	if len(p.visible()) == 0 && p.filterable {
		b.WriteString(t.Faint.Render("  No match: enter uses the typed id.") + "\n")
	}
	hint := "enter to confirm · esc to cancel"
	if p.back {
		hint = "enter to confirm · esc to go back"
	}
	b.WriteString("\n" + t.Faint.Render(hint) + "\n")
	v := tea.NewView(b.String())
	v.AltScreen = true // a full screen that leaves nothing behind
	return v
}

func runPicker(ctx context.Context, p *picker) (string, error) {
	final, err := tea.NewProgram(p, tea.WithContext(ctx)).Run()
	if err != nil {
		return "", err
	}
	fp := final.(*picker)
	if fp.err != nil {
		return "", fp.err
	}
	return fp.result, nil
}

// secretInput asks for an API key without showing it.
type secretInput struct {
	title, url string
	// note explains why the key is asked for; esc says what esc does.
	note, esc string
	input     textinput.Model
	result    string
	err       error
	width     int
}

func (s *secretInput) Init() tea.Cmd { return s.input.Focus() }

func (s *secretInput) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.width = msg.Width
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c":
			s.err = errLeave
			return s, tea.Quit
		case "esc":
			s.err = errBack
			return s, tea.Quit
		case "enter":
			if strings.TrimSpace(s.input.Value()) != "" {
				s.result = strings.TrimSpace(s.input.Value())
				return s, tea.Quit
			}
			return s, nil
		}
	}
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(msg)
	return s, cmd
}

func (s *secretInput) View() tea.View {
	t := ui.Current()
	w := max(s.width, 40)
	var b strings.Builder
	b.WriteString(t.Fg(t.Primary).Render(strings.Repeat("─", w)) + "\n")
	b.WriteString(t.Fg(t.Primary).Bold(true).Render(s.title) + "\n\n")
	if s.note != "" {
		b.WriteString(lipgloss.NewStyle().Width(w).Render(s.note) + "\n\n")
	}
	if s.url != "" {
		b.WriteString("Create a key at " + t.Bold.Render(s.url) + " and paste it here.\n\n")
	}
	b.WriteString("It is saved in " + displayRoot(filepath.Join(config.HomeDir(), "credentials.toml")) + ", readable only by you; the agent cannot read it.\n\n")
	b.WriteString(s.input.View() + "\n\n")
	b.WriteString(t.Faint.Render("enter to save · esc to "+s.esc) + "\n")
	v := tea.NewView(b.String())
	v.AltScreen = true
	return v
}

func runSecret(ctx context.Context, s *secretInput) (string, error) {
	in := textinput.New()
	in.Prompt = "❯ "
	in.EchoMode = textinput.EchoPassword
	in.EchoCharacter = '•'
	in.Placeholder = "paste the key"
	s.input = in
	if s.esc == "" {
		s.esc = "go back"
	}
	final, err := tea.NewProgram(s, tea.WithContext(ctx)).Run()
	if err != nil {
		return "", err
	}
	fs := final.(*secretInput)
	if fs.err != nil {
		return "", fs.err
	}
	return fs.result, nil
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	return s
}
