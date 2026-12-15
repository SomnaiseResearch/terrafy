package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"errors"
	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/llm/providers"
	"github.com/SomnaiseResearch/terrafy/internal/permission"
	"github.com/SomnaiseResearch/terrafy/internal/tftools"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
	"regexp"
)

// setting is one line of the settings panel. Choices cycle with enter and
// the arrow keys; text settings open an input line.
type setting struct {
	section, label, hint string
	choices              []string // empty: free text
	secret               bool
	// about explains the setting; desc explains each choice.
	about string
	desc  map[string]string
	get   func(m *model) string
	// set applies the value to the session and returns the config key and
	// value to save (key "" saves nothing), or an error.
	set func(m *model, v string) (string, any, error)
}

// settingsState is the open settings panel: one section at a time as a
// tab, or the matches of a search across every section.
type settingsState struct {
	items   []setting
	tab     int // the section shown
	choice  int // the chosen row among the rows on screen
	editing bool
	input   textinput.Model
	message string
	filter  string // search text; non-empty shows matches from every section
}

func (m model) openSettings() model {
	m.settings = &settingsState{items: m.settingItems()}
	return m
}

// sections are the section names in the order of the items.
func (st *settingsState) sections() []string {
	var out []string
	for _, it := range st.items {
		if len(out) == 0 || out[len(out)-1] != it.section {
			out = append(out, it.section)
		}
	}
	return out
}

// rows are the indexes of the items on screen: the current section, or
// every item whose name, section or help matches the search.
func (st *settingsState) rows() []int {
	var out []int
	q := strings.ToLower(strings.TrimSpace(st.filter))
	secs := st.sections()
	for i, it := range st.items {
		switch {
		case q != "":
			if matchesAll(it.searchText(), q) {
				out = append(out, i)
			}
		case len(secs) > 0 && it.section == secs[min(st.tab, len(secs)-1)]:
			out = append(out, i)
		}
	}
	return out
}

// current is the chosen setting, if a row is on screen.
func (st *settingsState) current() (setting, bool) {
	rows := st.rows()
	if len(rows) == 0 {
		return setting{}, false
	}
	return st.items[rows[min(st.choice, len(rows)-1)]], true
}

func (m model) settingItems() []setting {
	var items []setting
	items = append(items,
		setting{section: "Model", label: "Model", hint: "provider/model, for example anthropic/claude-opus-5-5 or deepseek/deepseek-flash",
			get: func(m *model) string { return m.app.ModelKey },
			set: func(m *model, v string) (string, any, error) {
				if m.running {
					return "", nil, errors.New("Terrafy is working; change the model when the turn has ended")
				}
				if err := m.app.SetModel(v); err != nil {
					return "", nil, err
				}
				return "model", m.app.ModelKey, nil
			}},
		setting{section: "Model", label: "Reasoning effort", choices: m.effortLevels(),
			get: func(m *model) string { return m.app.Agent.Effort() },
			set: func(m *model, v string) (string, any, error) {
				m.app.Agent.SetEffort(v)
				m.app.Cfg.Effort = v
				return "effort", v, nil
			}},
		setting{section: "Model", label: "Model for exploring", hint: "a cheaper model for explore sub-agents; empty uses the main model",
			get: func(m *model) string { return orDash(m.app.Cfg.SmallModel) },
			set: func(m *model, v string) (string, any, error) {
				if err := checkModelID(m, v); err != nil {
					return "", nil, err
				}
				m.app.Cfg.SmallModel = strings.TrimSpace(v)
				return "small_model", nilIfEmpty(v), nil
			}},
		setting{section: "Model", label: "Model for goal checks", hint: "an independent model that judges /goal; empty uses the main model; applies to new sessions",
			get: func(m *model) string { return orDash(m.app.Cfg.GoalModel) },
			set: func(m *model, v string) (string, any, error) {
				if err := checkModelID(m, v); err != nil {
					return "", nil, err
				}
				m.app.Cfg.GoalModel = strings.TrimSpace(v)
				return "goal_model", nilIfEmpty(v), nil
			}},
	)
	for _, c := range providerChoices {
		if llm.Presets[c.id].Local {
			continue
		}
		id := c.id
		items = append(items, setting{section: "API keys", label: c.name, secret: true, hint: "paste the key, or none to remove it; " + c.keyURL,
			get: func(m *model) string {
				if m.app.Cfg.StoredKeys[id] != "" {
					return "saved"
				}
				return "-"
			},
			set: func(m *model, v string) (string, any, error) {
				if err := config.SaveAPIKey(m.app.Home, id, v); err != nil {
					return "", nil, err
				}
				if m.app.Cfg.StoredKeys == nil {
					m.app.Cfg.StoredKeys = map[string]string{}
				}
				m.app.Cfg.StoredKeys[id] = strings.TrimSpace(v)
				if strings.HasPrefix(m.app.ModelKey, id+"/") {
					// The running provider picks the new key up.
					if err := m.app.SetModel(m.app.ModelKey); err != nil {
						return "", nil, err
					}
				}
				return "", nil, nil
			}})
	}
	items = append(items,
		setting{section: "Permissions", label: "Mode", choices: []string{"normal", "accept-edits", "plan", "auto"},
			hint: "for this session, as shift+tab; new sessions start in permissions.mode of the configuration",
			get:  func(m *model) string { return modeName(m.app.Perms.Mode()) },
			set: func(m *model, v string) (string, any, error) {
				md, err := permission.ParseMode(v)
				if err != nil {
					return "", nil, err
				}
				m.app.Perms.SetMode(md)
				return "", nil, nil
			}},
		setting{section: "Permissions", label: "Deployment target", choices: []string{"sandbox", "none", "cloud"}, hint: "cloud is for this session only: real applies need you to choose it each time",
			get: func(m *model) string { return m.app.Target() },
			set: func(m *model, v string) (string, any, error) {
				if err := m.app.SetTarget(v); err != nil {
					return "", nil, err
				}
				if v == "cloud" {
					return "", nil, nil
				}
				return "target", v, nil
			}},
		setting{section: "Permissions", label: "Shell sandbox", choices: []string{"auto", "off"}, hint: "applies to new sessions",
			get: func(m *model) string { return orAuto(m.app.Cfg.Permissions.ShellSandbox) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Permissions.ShellSandbox = v
				return "permissions.shell_sandbox", v, nil
			}},
		setting{section: "Permissions", label: "Terraform guard", choices: []string{"auto", "off"}, hint: "applies to new sessions",
			get: func(m *model) string { return orAuto(m.app.Cfg.Permissions.TerraformGuard) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Permissions.TerraformGuard = v
				return "permissions.terraform_guard", v, nil
			}},
		setting{section: "Quality gate", label: "Gate", choices: []string{"on", "off"},
			get: func(m *model) string { return onOff(m.app.Cfg.Gate.Enabled) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Gate.Enabled = v == "on"
				m.app.Agent.SetGate(m.app.GateFor())
				return "gate.enabled", v == "on", nil
			}},
		setting{section: "Quality gate", label: "Blocks from", choices: []string{"critical", "high", "medium", "low"},
			get: func(m *model) string { return m.app.Cfg.Gate.FailOn },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Gate.FailOn = v
				return "gate.fail_on", v, nil
			}},
		setting{section: "Quality gate", label: "Rounds", choices: []string{"1", "2", "3", "4", "5"},
			get: func(m *model) string { return strconv.Itoa(m.app.Cfg.Gate.MaxRounds) },
			set: func(m *model, v string) (string, any, error) {
				n, _ := strconv.Atoi(v)
				m.app.Cfg.Gate.MaxRounds = n
				return "gate.max_rounds", n, nil
			}},
		setting{section: "Quality gate", label: "Offline plan", choices: []string{"note", "block", "off"},
			get: func(m *model) string { return m.app.Cfg.Gate.MockPlan },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Gate.MockPlan = v
				return "gate.mock_plan", v, nil
			}},
		setting{section: "Quality gate", label: "Sandbox deployment", choices: []string{"off", "note", "block"}, hint: "applies AWS modules in the local emulator at the end of a turn",
			get: func(m *model) string { return orOff(m.app.Cfg.Gate.Deploy) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Gate.Deploy = v
				return "gate.deploy", v, nil
			}},
	)
	for _, sc := range []string{"policy", "tflint", "trivy", "checkov", "kics"} {
		name := sc
		items = append(items, setting{section: "Quality gate", label: "Scanner " + name, choices: []string{"on", "off"},
			get: func(m *model) string { return onOff(slices.Contains(m.app.Cfg.Gate.Scanners, name)) },
			set: func(m *model, v string) (string, any, error) {
				list := slices.DeleteFunc(slices.Clone(m.app.Cfg.Gate.Scanners), func(s string) bool { return s == name })
				if v == "on" {
					list = append(list, name)
				}
				m.app.Cfg.Gate.Scanners = list
				return "gate.scanners", list, nil
			}})
	}
	items = append(items,
		setting{section: "Context", label: "Context management", choices: []string{agent.ContextSelf, agent.ContextAuto, agent.ContextOff},
			get: func(m *model) string { return m.app.Cfg.Context.Management },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Context.Management = v
				m.app.Agent.SetContextMode(v)
				if v == agent.ContextSelf {
					m.app.Tools.Add(m.app.Agent.ContextTool())
				} else {
					m.app.Tools.Remove("context")
				}
				return "context.management", v, nil
			}},
		setting{section: "Interface", label: "Theme", choices: []string{"auto", "dark", "light"},
			get: func(m *model) string { return orAuto(m.app.Cfg.UI.Theme) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.UI.Theme = v
				ui.SetTheme(v)
				m.md = markdown{}
				styleInput(&m.input)
				return "ui.theme", v, nil
			}},
		setting{section: "Interface", label: "Reasoning", choices: []string{"line", "full", "off"},
			get: func(m *model) string { return m.app.Cfg.UI.ThinkingMode() },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.UI.Thinking = v
				return "ui.thinking", v, nil
			}},
		setting{section: "Interface", label: "Notifications", choices: []string{"auto", "bell", "off"},
			get: func(m *model) string { return m.app.Cfg.UI.NotifyMode() },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.UI.Notify = v
				return "ui.notify", v, nil
			}},
		setting{section: "Sandbox", label: "Emulator", choices: []string{"auto", "floci", "aws-emulator", "moto", "localstack"},
			get: func(m *model) string { return orAuto(m.app.Cfg.Sandbox.Engine) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Sandbox.Engine = v
				return "sandbox.engine", v, nil
			}},
		setting{section: "Web", label: "Search service", choices: []string{"auto", "brave", "tavily", "exa", "searxng", "parallel", "exa-free", "keenable", "duckduckgo"},
			about: "Where web_search asks. " + searchOrder(m),
			get:   func(m *model) string { return orAuto(m.app.Cfg.Web.Search) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Web.Search = v
				m.app.RefreshWebTools()
				return "web.search", v, nil
			}},
		setting{section: "Web", label: "Free services", choices: []string{"on", "off"},
			get: func(m *model) string { return onOff(m.app.Cfg.Web.FreeOn()) },
			set: func(m *model, v string) (string, any, error) {
				on := v == "on"
				m.app.Cfg.Web.Free = &on
				m.app.RefreshWebTools()
				return "web.free", on, nil
			}},
		setting{section: "Web", label: "SearXNG URL", hint: "base URL of a SearXNG instance with JSON output, for example http://localhost:8888",
			get: func(m *model) string { return orDash(m.app.Cfg.Web.SearxURL) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Web.SearxURL = strings.TrimSpace(v)
				m.app.RefreshWebTools()
				return "web.searx_url", nilIfEmpty(strings.TrimSpace(v)), nil
			}},
	)
	for _, w := range webKeyChoices {
		id, name := w.id, w.name
		items = append(items, setting{section: "Web", label: name + " key", secret: true, hint: "paste the key, or none to remove it; " + w.url,
			get: func(m *model) string {
				if m.app.Cfg.StoredKeys[id] != "" {
					return "saved"
				}
				return "-"
			},
			set: func(m *model, v string) (string, any, error) {
				if err := config.SaveAPIKey(m.app.Home, id, v); err != nil {
					return "", nil, err
				}
				if m.app.Cfg.StoredKeys == nil {
					m.app.Cfg.StoredKeys = map[string]string{}
				}
				m.app.Cfg.StoredKeys[id] = strings.TrimSpace(v)
				m.app.RefreshWebTools()
				return "", nil, nil
			}})
	}
	items = append(items,
		setting{section: "Cloud", label: "Main cloud", choices: []string{"auto", "aws", "azure", "gcp"},
			get: func(m *model) string { return orAuto(m.app.Cfg.Cloud.Main) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Cloud.Main = v
				if n := tftools.CloudName(v); n != "" {
					m.app.Agent.Remind("The user set the main cloud to " + n + ": when a request names no cloud, build for " + n + " without asking which cloud.")
				} else {
					m.app.Agent.Remind("The user cleared the main cloud: take the cloud from the request or the workspace, and ask when neither names one.")
				}
				return "cloud.main", v, nil
			}},
		setting{section: "Cloud", label: "AWS profile", hint: "read-only lookups use this profile; empty uses the default chain",
			get: func(m *model) string { return orDash(m.app.Cfg.Cloud.AWS.Profile) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Cloud.AWS.Profile = strings.TrimSpace(v)
				return "cloud.aws.profile", nilIfEmpty(v), nil
			}},
		setting{section: "Cloud", label: "AWS region",
			get: func(m *model) string { return orDash(m.app.Cfg.Cloud.AWS.Region) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Cloud.AWS.Region = strings.TrimSpace(v)
				return "cloud.aws.region", nilIfEmpty(v), nil
			}},
		setting{section: "Cloud", label: "Azure subscription",
			get: func(m *model) string { return orDash(m.app.Cfg.Cloud.Azure.Subscription) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Cloud.Azure.Subscription = strings.TrimSpace(v)
				return "cloud.azure.subscription", nilIfEmpty(v), nil
			}},
		setting{section: "Cloud", label: "Google Cloud project",
			get: func(m *model) string { return orDash(m.app.Cfg.Cloud.GCP.Project) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Cloud.GCP.Project = strings.TrimSpace(v)
				return "cloud.gcp.project", nilIfEmpty(v), nil
			}},
	)
	return describe(items)
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func orAuto(s string) string {
	if s == "" {
		return "auto"
	}
	return s
}

func orOff(s string) string {
	if s == "" {
		return "off"
	}
	return s
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func nilIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return strings.TrimSpace(s)
}

func modeName(md permission.Mode) string {
	if md == permission.ModeDefault {
		return "normal"
	}
	return string(md)
}

// webKeyChoices are the search services that take a key.
var webKeyChoices = []struct{ id, name, url string }{
	{"brave", "Brave Search", "https://brave.com/search/api/"},
	{"tavily", "Tavily", "https://app.tavily.com"},
	{"exa", "Exa", "https://dashboard.exa.ai/api-keys"},
}

// searchOrder says where searches go now, in the words of the settings.
func searchOrder(m model) string {
	if m.app == nil {
		return ""
	}
	names := map[string]string{"brave": "Brave", "tavily": "Tavily", "exa": "Exa", "searxng": "SearXNG", "duckduckgo": "DuckDuckGo"}
	order := tools.WebSearchTool{Backend: m.app.Cfg.Web.Search, SearxURL: m.app.Cfg.Web.SearxURL, Keys: m.app.Cfg.StoredKeys, NoFree: !m.app.Cfg.Web.FreeOn()}.Backends()
	var parts []string
	ring := false
	for _, b := range order {
		switch b {
		case "parallel", "exa-free", "keenable":
			if !ring {
				parts = append(parts, "Parallel, Exa and Keenable in turn")
				ring = true
			}
		default:
			parts = append(parts, names[b])
		}
	}
	if len(parts) == 0 {
		return "Right now nothing: no key, no SearXNG URL and the free services are off."
	}
	return "Right now: " + strings.Join(parts, ", then ") + "."
}

// effortLevels are the reasoning efforts the current model accepts, all
// five when the model does not say.
func (m model) effortLevels() []string {
	if m.app != nil && m.app.Agent != nil {
		if lv := m.app.Agent.Model().EffortLevels; len(lv) > 0 {
			return lv
		}
	}
	return []string{"low", "medium", "high", "xhigh", "max"}
}

// applySetting sets an item, saves it to the user config and returns a
// line that says what happened.
func (m *model) applySetting(it setting, v string) string {
	t := ui.Current()
	key, val, err := it.set(m, v)
	if err != nil {
		return t.Fg(t.Error).Render("✗ " + err.Error())
	}
	done := t.Fg(t.Success).Render("✓ ") + it.label + ": " + t.Bold.Render(it.get(m))
	if strings.TrimSpace(v) == "" {
		done = t.Fg(t.Success).Render("✓ ") + it.label + " cleared"
	}
	if key == "" {
		return done
	}
	if err := config.SetUserValue(m.app.Home, key, val); err != nil {
		return t.Fg(t.Error).Render("✗ not saved: " + err.Error())
	}
	return done + t.Faint.Render("  saved")
}

// isToggle reports whether a setting switches between two states, so
// enter flips it instead of opening a list.
func isToggle(choices []string) bool {
	return len(choices) == 2 && (choices[0] == "on" || choices[0] == "auto") && choices[1] == "off"
}

func (m model) settingsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	st := m.settings
	if st.editing {
		it, _ := st.current()
		switch msg.String() {
		case "esc":
			st.editing, st.message = false, ""
			return m, nil
		case "enter":
			st.editing = false
			if it.secret && strings.EqualFold(strings.TrimSpace(st.input.Value()), "none") {
				st.message = m.applySetting(it, "")
				st.items = m.settingItems()
				return m, nil
			}
			if it.secret && strings.TrimSpace(st.input.Value()) == "" {
				// Enter on an empty field used to delete the saved key.
				st.message = it.label + ": nothing entered, the key is unchanged"
				return m, nil
			}
			st.message = m.applySetting(it, st.input.Value())
			st.items = m.settingItems()
			return m, nil
		}
		var cmd tea.Cmd
		st.input, cmd = st.input.Update(msg)
		return m, cmd
	}
	rows := st.rows()
	secs := st.sections()
	switch msg.String() {
	case "ctrl+c":
		m.settings = nil
		return m, nil
	case "esc":
		if st.filter != "" {
			st.filter, st.choice = "", 0
			return m, nil
		}
		m.settings = nil
		return m, nil
	case "up":
		if len(rows) > 0 {
			st.choice = (st.choice - 1 + len(rows)) % len(rows)
		}
		st.message = ""
	case "down":
		if len(rows) > 0 {
			st.choice = (st.choice + 1) % len(rows)
		}
		st.message = ""
	case "left", "shift+tab":
		if st.filter == "" && len(secs) > 0 {
			st.tab, st.choice, st.message = (st.tab-1+len(secs))%len(secs), 0, ""
		}
	case "right", "tab":
		if st.filter == "" && len(secs) > 0 {
			st.tab, st.choice, st.message = (st.tab+1)%len(secs), 0, ""
		}
	case "backspace":
		if r := []rune(st.filter); len(r) > 0 {
			st.filter, st.choice = string(r[:len(r)-1]), 0
		}
	case "space", " ":
		if st.filter != "" {
			st.filter += " "
			return m, nil
		}
		if it, ok := st.current(); ok {
			return m.changeSetting(it)
		}
	case "enter":
		if it, ok := st.current(); ok {
			return m.changeSetting(it)
		}
	default:
		if msg.Text != "" && msg.Text != " " {
			st.filter += msg.Text
			st.choice, st.message = 0, ""
		}
	}
	return m, nil
}

// changeSetting acts on the chosen row: a toggle flips, fixed values open
// a selection list, the model opens the list of models, and text opens an
// input line.
func (m model) changeSetting(it setting) (tea.Model, tea.Cmd) {
	st := m.settings
	switch {
	case it.label == "Model":
		return m.modelPicker(it), nil
	case isToggle(it.choices):
		next := it.choices[0]
		if it.get(&m) == next {
			next = it.choices[1]
		}
		st.message = m.applySetting(it, next)
		st.items = m.settingItems()
		return m, nil
	case len(it.choices) > 0:
		return m.settingPicker(it), nil
	}
	in := textinput.New()
	in.Prompt = it.label + ": "
	in.Placeholder = it.hint
	if it.secret {
		in.EchoMode = textinput.EchoPassword
		in.EchoCharacter = '•'
	} else if v := it.get(&m); v != "-" {
		in.SetValue(v)
	}
	in.SetWidth(max(m.width-len(it.label)-6, 20))
	st.input = in
	st.editing = true
	return m, st.input.Focus()
}

// tabBar draws the sections, the current one highlighted, and keeps the
// current one in view on narrow terminals.
func (m model) tabBar(w int) string {
	t := ui.Current()
	secs := m.settings.sections()
	cur := min(m.settings.tab, len(secs)-1)
	render := func(i int) string {
		if i == cur {
			return t.Fg(t.Primary).Reverse(true).Bold(true).Padding(0, 1).Render(secs[i])
		}
		return t.Faint.Padding(0, 1).Render(secs[i])
	}
	from, to := 0, len(secs)
	width := func() int {
		n := 0
		for i := from; i < to; i++ {
			n += lipgloss.Width(render(i)) + 1
		}
		return n + 4
	}
	for width() > w && to-from > 1 {
		if cur-from > to-1-cur {
			from++
		} else {
			to--
		}
	}
	var parts []string
	if from > 0 {
		parts = append(parts, t.Faint.Render("‹"))
	}
	for i := from; i < to; i++ {
		parts = append(parts, render(i))
	}
	if to < len(secs) {
		parts = append(parts, t.Faint.Render("›"))
	}
	return strings.Join(parts, " ")
}

// settingValue renders the value of a row: toggles as on or off, keys as
// saved or missing, other values in the accent color.
func (m model) settingValue(it setting) string {
	t := ui.Current()
	v := it.get(&m)
	switch {
	case isToggle(it.choices) && v == "off":
		return t.Faint.Render("○ off")
	case isToggle(it.choices):
		return t.Fg(t.Success).Render("● " + v)
	case it.secret && v == "saved":
		return t.Fg(t.Success).Render("● saved")
	case it.secret:
		return t.Faint.Render("○ not set")
	case v == "" || v == "-":
		return t.Faint.Render("not set")
	}
	return t.Fg(t.Accent).Render(v)
}

func (m model) settingsView(w int) string {
	t := ui.Current()
	st := m.settings
	var b strings.Builder
	b.WriteString(t.Fg(t.Primary).Render(strings.Repeat("─", w)) + "\n")
	// Lines are clipped with an ellipsis; the terminal cut them silently.
	b.WriteString(t.Fg(t.Primary).Bold(true).Render("Settings") + t.Faint.Render(clip("  saved to "+displayRoot(config.UserConfigPath(m.app.Home))+" and used right away", w-8)) + "\n\n")
	rows := st.rows()
	if st.filter != "" {
		b.WriteString(t.Fg(t.Primary).Render("⌕ ") + st.filter + t.Fg(t.Primary).Render("▏") + t.Faint.Render(fmt.Sprintf("  %d of %d settings", len(rows), len(st.items))) + "\n\n")
	} else {
		b.WriteString(m.tabBar(w) + "\n\n")
	}
	label := func(it setting) string {
		if st.filter != "" {
			return it.section + " · " + it.label
		}
		return it.label
	}
	labelW := 0
	for _, i := range rows {
		labelW = max(labelW, lipgloss.Width(label(st.items[i])))
	}
	labelW = min(labelW, max(w/2, 16))
	limit := max(m.height-20, 5)
	choice := min(st.choice, max(len(rows)-1, 0))
	start := max(0, min(choice-limit/2, len(rows)-limit))
	end := min(len(rows), start+limit)
	if len(rows) == 0 {
		b.WriteString(t.Faint.Render("  no setting matches") + "\n")
	}
	for r := start; r < end; r++ {
		it := st.items[rows[r]]
		marker, name := "  ", clip(label(it), labelW)
		style := lipgloss.NewStyle()
		if r == choice {
			marker = t.Fg(t.Primary).Bold(true).Render("❯ ")
			style = t.Fg(t.Primary).Bold(true)
		}
		pad := strings.Repeat(" ", max(0, labelW-lipgloss.Width(name))+3)
		b.WriteString(marker + style.Render(name) + pad + m.settingValue(it) + "\n")
	}
	if hidden := len(rows) - (end - start); hidden > 0 {
		b.WriteString(t.Faint.Render(fmt.Sprintf("  ↑↓ %d more", hidden)) + "\n")
	}
	b.WriteString("\n")
	if st.editing {
		b.WriteString(st.input.View() + "\n" + t.Faint.Render("enter to save · esc to cancel") + "\n")
		return b.String()
	}
	if it, ok := st.current(); ok {
		about := it.about
		if about == "" {
			about = it.hint
		}
		if about != "" {
			b.WriteString(t.Faint.Render(lipgloss.NewStyle().Width(w).Render(about)) + "\n")
		}
		if d := it.desc[it.get(&m)]; d != "" {
			b.WriteString(t.Faint.Render("Now: ") + it.get(&m) + t.Faint.Render(", "+d) + "\n")
		}
	}
	if st.message != "" {
		b.WriteString(st.message + "\n")
	}
	keys := "↑↓ choose · enter change · ←→ section · type to search · esc close"
	if st.filter != "" {
		keys = "↑↓ choose · enter change · esc clear the search"
	}
	b.WriteString(t.Faint.Render(clip(keys, w)) + "\n")
	return b.String()
}

// checkModelID accepts an empty value (the main model) or provider/model
// with a provider Terrafy knows or the configuration defines.
func checkModelID(m *model, v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	provider, id := llm.SplitModel(v)
	if provider == "" || id == "" {
		return fmt.Errorf("%q is not provider/model, for example deepseek/deepseek-flash", v)
	}
	if _, err := providers.Resolve(m.app.Cfg, provider); err != nil {
		return err
	}
	return nil
}

// settingNote is what a change adds below its result: the warning for
// real applies, the meaning of a permission mode.
func settingNote(it setting, v string) string {
	t := ui.Current()
	switch {
	case it.label == "Deployment target" && v == "cloud":
		return "\n" + t.Fg(t.Warning).Render("  Real applies are possible now. Every apply shows the plan and needs you to type apply.")
	case it.label == "Mode":
		if md, err := permission.ParseMode(v); err == nil {
			return t.Faint.Render("  " + modeHelp(md))
		}
	}
	return ""
}

// linkRE matches a link in a hint (console.anthropic.com/settings/keys).
var linkRE = regexp.MustCompile(`(?i)^(https?://|[a-z0-9-]+(\.[a-z0-9-]+)+/)`)

// searchText is what the settings search looks through: names and
// descriptions without their links, so "settings" no longer finds the
// Anthropic key through its console address.
func (it setting) searchText() string {
	var words []string
	for _, w := range strings.Fields(it.section + " " + it.label + " " + it.about + " " + it.hint) {
		if !linkRE.MatchString(w) {
			words = append(words, w)
		}
	}
	return strings.ToLower(strings.Join(words, " "))
}

// matchesAll reports whether every word of the query is in text.
func matchesAll(text, query string) bool {
	for _, w := range strings.Fields(query) {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}
