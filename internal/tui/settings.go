package tui

import (
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/permission"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

// setting is one line of the settings panel. Choices cycle with enter and
// the arrow keys; text settings open an input line.
type setting struct {
	section, label, hint string
	choices              []string // empty: free text
	secret               bool
	get                  func(m *model) string
	// set applies the value to the session and returns the config key and
	// value to save (key "" saves nothing), or an error.
	set func(m *model, v string) (string, any, error)
}

// settingsState is the open settings panel.
type settingsState struct {
	items   []setting
	choice  int
	editing bool
	input   textinput.Model
	message string
}

func (m model) openSettings() model {
	m.settings = &settingsState{items: m.settingItems()}
	return m
}

func (m model) settingItems() []setting {
	var items []setting
	items = append(items,
		setting{section: "Model", label: "Model", hint: "provider/model, for example anthropic/claude-opus-5-5 or deepseek/deepseek-flash",
			get: func(m *model) string { return m.app.ModelKey },
			set: func(m *model, v string) (string, any, error) {
				if err := m.app.SetModel(v); err != nil {
					return "", nil, err
				}
				return "model", m.app.ModelKey, nil
			}},
		setting{section: "Model", label: "Reasoning effort", choices: []string{"low", "medium", "high", "xhigh", "max"},
			get: func(m *model) string { return m.app.Agent.Effort() },
			set: func(m *model, v string) (string, any, error) {
				m.app.Agent.SetEffort(v)
				m.app.Cfg.Effort = v
				return "effort", v, nil
			}},
		setting{section: "Model", label: "Model for exploring", hint: "a cheaper model for explore sub-agents; empty uses the main model",
			get: func(m *model) string { return orDash(m.app.Cfg.SmallModel) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.SmallModel = strings.TrimSpace(v)
				return "small_model", nilIfEmpty(v), nil
			}},
		setting{section: "Model", label: "Model for goal checks", hint: "an independent model that judges /goal; empty uses the main model; applies to new sessions",
			get: func(m *model) string { return orDash(m.app.Cfg.GoalModel) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.GoalModel = strings.TrimSpace(v)
				return "goal_model", nilIfEmpty(v), nil
			}},
	)
	for _, c := range providerChoices {
		if llm.Presets[c.id].Local {
			continue
		}
		id := c.id
		items = append(items, setting{section: "API keys", label: c.name, secret: true, hint: "paste the key; " + c.keyURL,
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
			get: func(m *model) string { return modeName(m.app.Perms.Mode()) },
			set: func(m *model, v string) (string, any, error) {
				md, err := permission.ParseMode(v)
				if err != nil {
					return "", nil, err
				}
				m.app.Perms.SetMode(md)
				return "permissions.mode", string(md), nil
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
				if v != "auto" {
					ui.SetTheme(v)
					m.md = markdown{}
				}
				return "ui.theme", v, nil
			}},
		setting{section: "Sandbox", label: "Emulator", choices: []string{"auto", "floci", "aws-emulator", "moto", "localstack"},
			get: func(m *model) string { return orAuto(m.app.Cfg.Sandbox.Engine) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Sandbox.Engine = v
				return "sandbox.engine", v, nil
			}},
		setting{section: "Cloud context", label: "AWS profile", hint: "read-only lookups use this profile; empty uses the default chain",
			get: func(m *model) string { return orDash(m.app.Cfg.Cloud.AWS.Profile) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Cloud.AWS.Profile = strings.TrimSpace(v)
				return "cloud.aws.profile", nilIfEmpty(v), nil
			}},
		setting{section: "Cloud context", label: "AWS region",
			get: func(m *model) string { return orDash(m.app.Cfg.Cloud.AWS.Region) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Cloud.AWS.Region = strings.TrimSpace(v)
				return "cloud.aws.region", nilIfEmpty(v), nil
			}},
		setting{section: "Cloud context", label: "Azure subscription",
			get: func(m *model) string { return orDash(m.app.Cfg.Cloud.Azure.Subscription) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Cloud.Azure.Subscription = strings.TrimSpace(v)
				return "cloud.azure.subscription", nilIfEmpty(v), nil
			}},
		setting{section: "Cloud context", label: "Google Cloud project",
			get: func(m *model) string { return orDash(m.app.Cfg.Cloud.GCP.Project) },
			set: func(m *model, v string) (string, any, error) {
				m.app.Cfg.Cloud.GCP.Project = strings.TrimSpace(v)
				return "cloud.gcp.project", nilIfEmpty(v), nil
			}},
	)
	return items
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

// applySetting sets an item, saves it to the user config and reports what
// happened.
func (m *model) applySetting(it setting, v string) {
	key, val, err := it.set(m, v)
	st := m.settings
	switch {
	case err != nil:
		st.message = ui.Current().Fg(ui.Current().Error).Render(err.Error())
	case key == "":
		st.message = it.label + ": " + it.get(m)
	default:
		if err := config.SetUserValue(m.app.Home, key, val); err != nil {
			st.message = ui.Current().Fg(ui.Current().Error).Render("not saved: " + err.Error())
			return
		}
		st.message = it.label + ": " + it.get(m) + ui.Current().Faint.Render("  saved to "+displayRoot(config.UserConfigPath(m.app.Home)))
	}
}

func (m model) settingsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	st := m.settings
	it := st.items[st.choice]
	if st.editing {
		switch msg.String() {
		case "esc":
			st.editing = false
			return m, nil
		case "enter":
			st.editing = false
			if it.secret && strings.TrimSpace(st.input.Value()) == "" {
				// Enter on an empty field used to delete the saved key.
				st.message = it.label + ": nothing entered, the key is unchanged"
				return m, nil
			}
			m.applySetting(it, st.input.Value())
			st.items = m.settingItems()
			return m, nil
		}
		var cmd tea.Cmd
		st.input, cmd = st.input.Update(msg)
		return m, cmd
	}
	switch msg.String() {
	case "esc", "q", "ctrl+c":
		m.settings = nil
		return m, nil
	case "up", "k":
		st.choice = (st.choice - 1 + len(st.items)) % len(st.items)
		st.message = ""
	case "down", "j", "tab":
		st.choice = (st.choice + 1) % len(st.items)
		st.message = ""
	case "enter", "right", "l", " ", "left", "h":
		if len(it.choices) == 0 {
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
		cur := slices.Index(it.choices, it.get(&m))
		step := 1
		if k := msg.String(); k == "left" || k == "h" {
			step = len(it.choices) - 1
		}
		next := it.choices[(max(cur, 0)+step)%len(it.choices)]
		if cur < 0 {
			next = it.choices[0]
		}
		m.applySetting(it, next)
		st.items = m.settingItems()
	}
	return m, nil
}

func (m model) settingsView(w int) string {
	t := ui.Current()
	st := m.settings
	var b strings.Builder
	b.WriteString(t.Fg(t.Primary).Render(strings.Repeat("─", w)) + "\n")
	b.WriteString(t.Fg(t.Primary).Bold(true).Render("Settings") + t.Faint.Render("  saved to "+displayRoot(config.UserConfigPath(m.app.Home))+" and used right away") + "\n")
	// A window around the selection keeps the panel on screen.
	// Title, footer, status line and up to seven section headings must fit
	// beside the items.
	limit := max(m.height-20, 6)
	start := max(0, min(st.choice-limit/2, len(st.items)-limit))
	end := min(len(st.items), start+limit)
	section := ""
	if start > 0 {
		section = st.items[start-1].section
	}
	labelW := 0
	for _, it := range st.items {
		labelW = max(labelW, lipgloss.Width(it.label))
	}
	for i := start; i < end; i++ {
		it := st.items[i]
		if it.section != section {
			section = it.section
			b.WriteString("\n" + t.Bold.Render(section) + "\n")
		}
		marker, label := "  ", it.label
		val := it.get(&m)
		valStyle := t.Fg(t.Accent)
		if i == st.choice {
			marker = t.Fg(t.Primary).Render("❯ ")
			label = t.Fg(t.Primary).Render(it.label)
		}
		line := marker + label + strings.Repeat(" ", labelW-lipgloss.Width(it.label)+3) + valStyle.Render(val)
		if len(it.choices) > 0 && i == st.choice {
			line += t.Faint.Render("  (" + strings.Join(it.choices, " · ") + ")")
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n")
	cur := st.items[st.choice]
	switch {
	case st.editing:
		b.WriteString(st.input.View() + "\n" + t.Faint.Render("enter to save · esc to cancel") + "\n")
	default:
		if st.message != "" {
			b.WriteString(st.message + "\n")
		} else if cur.hint != "" {
			b.WriteString(t.Faint.Render(cur.hint) + "\n")
		}
		b.WriteString(t.Faint.Render("↑↓ to move · enter or ←→ to change · esc to close") + "\n")
	}
	return b.String()
}
