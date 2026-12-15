package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
)

var (
	keyEnter = tea.KeyPressMsg{Code: tea.KeyEnter}
	keyDown  = tea.KeyPressMsg{Code: tea.KeyDown}
	keyRight = tea.KeyPressMsg{Code: tea.KeyRight}
	keyLeft  = tea.KeyPressMsg{Code: tea.KeyLeft}
	keyEsc   = tea.KeyPressMsg{Code: tea.KeyEscape}
)

func typed(s string) tea.KeyPressMsg { return tea.KeyPressMsg{Code: rune(s[0]), Text: s} }

// TestPickerChoosesFiltersAndCancels: digits and arrows pick in short
// lists, typing filters long ones, esc chooses nothing, and a free list
// takes a typed value nothing matches (a model id it does not know).
func TestPickerChoosesFiltersAndCancels(t *testing.T) {
	var got string
	apply := func(m model, v string) (model, tea.Cmd) { got = v; return m, nil }
	levels := func() *pickerState {
		return &pickerState{title: "Level", apply: apply,
			items: []pickItem{{"low", "low", ""}, {"high", "high", ""}, {"max", "max", ""}}}
	}
	m := pasteModel()
	m.picker = levels()
	if tm, _ := m.pickerKey(typed("2")); got != "high" || tm.(model).picker != nil {
		t.Fatalf("the digit 2 chose %q", got)
	}
	m.picker, got = levels(), ""
	tm, _ := m.pickerKey(keyDown)
	tm, _ = tm.(model).pickerKey(keyDown)
	tm.(model).pickerKey(keyEnter)
	if got != "max" {
		t.Fatalf("two downs and enter chose %q", got)
	}
	m.picker, got = levels(), ""
	if tm, _ := m.pickerKey(keyEsc); got != "" || tm.(model).picker != nil {
		t.Fatal("esc chose a value or left the list open")
	}
	models := func() *pickerState {
		return &pickerState{title: "Model", filterable: true, free: true, apply: apply,
			items: []pickItem{{"anthropic/claude-opus-5-5", "anthropic/claude-opus-5-5", "Claude Opus 5.5"}, {"deepseek/deepseek-flash", "deepseek/deepseek-flash", ""}}}
	}
	m.picker, got = models(), ""
	tm = m
	for _, r := range "flash" {
		tm, _ = tm.(model).pickerKey(typed(string(r)))
	}
	tm.(model).pickerKey(keyEnter)
	if got != "deepseek/deepseek-flash" {
		t.Fatalf("filtering for flash chose %q", got)
	}
	m.picker, got = models(), ""
	tm = m
	for _, r := range "ollama/qwen3" {
		tm, _ = tm.(model).pickerKey(typed(string(r)))
	}
	tm.(model).pickerKey(keyEnter)
	if got != "ollama/qwen3" {
		t.Fatalf("a typed model id gave %q", got)
	}
}

// TestEffortListShowsTheModelsLevels: /effort without a level opens a list
// of the levels the current model accepts (DeepSeek Flash knows three),
// and the choice is applied and saved.
func TestEffortListShowsTheModelsLevels(t *testing.T) {
	home := t.TempDir()
	a := &app.App{Cfg: config.Defaults(), Home: home}
	a.Agent = agent.New(agent.Options{Model: llm.LookupModel("deepseek", "deepseek-flash")}, func(agent.Event) {})
	m := pasteModel()
	m.app = a
	tm, _ := m.runCommand("/effort")
	p := tm.(model).picker
	if p == nil || p.title != "Reasoning effort" {
		t.Fatalf("/effort opened %+v", p)
	}
	var values []string
	for _, it := range p.items {
		values = append(values, it.value)
		if it.desc == "" {
			t.Errorf("%s has no description", it.value)
		}
	}
	if strings.Join(values, ",") != "low,high,max" {
		t.Fatalf("levels %v", values)
	}
	tm.(model).pickerKey(typed("2"))
	if a.Agent.Effort() != "high" {
		t.Fatalf("effort is %q", a.Agent.Effort())
	}
	data, _ := os.ReadFile(filepath.Join(home, "config.toml"))
	if !strings.Contains(string(data), "high") {
		t.Fatalf("the choice was not saved: %q", data)
	}
}

// TestSettingsTabsToggleListAndSearch: one section at a time, enter flips
// a toggle and opens a list for more values, and typing searches every
// section.
func TestSettingsTabsToggleListAndSearch(t *testing.T) {
	val := map[string]string{"Gate": "on", "Theme": "auto"}
	item := func(section, label string, choices ...string) setting {
		return setting{section: section, label: label, choices: choices,
			get: func(*model) string { return val[label] },
			set: func(_ *model, v string) (string, any, error) { val[label] = v; return "", nil, nil }}
	}
	fresh := func() model {
		m := pasteModel()
		m.app = &app.App{Cfg: config.Defaults(), Home: t.TempDir()}
		m.app.Agent = agent.New(agent.Options{}, func(agent.Event) {})
		m.settings = &settingsState{items: []setting{item("Quality gate", "Gate", "on", "off"), item("Interface", "Theme", "auto", "dark", "light")}}
		return m
	}
	key := func(m model, k tea.KeyPressMsg) model {
		tm, _ := m.settingsKey(k)
		return tm.(model)
	}
	m := fresh()
	if it, _ := m.settings.current(); it.label != "Gate" || len(m.settings.rows()) != 1 {
		t.Fatalf("the first section shows %d rows, chosen %q", len(m.settings.rows()), it.label)
	}
	if it, _ := key(m, keyRight).settings.current(); it.label != "Theme" {
		t.Fatalf("right shows %q", it.label)
	}
	m = key(fresh(), keyEnter)
	if val["Gate"] != "off" || !strings.Contains(m.settings.message, "Gate") {
		t.Fatalf("enter on a toggle: gate %q, message %q", val["Gate"], m.settings.message)
	}
	m = key(key(fresh(), keyRight), keyEnter)
	if m.picker == nil || m.picker.title != "Theme" {
		t.Fatal("enter on a setting with three values opened no list")
	}
	m = fresh()
	for _, r := range "them" {
		m = key(m, typed(string(r)))
	}
	if rows := m.settings.rows(); len(rows) != 1 || m.settings.items[rows[0]].label != "Theme" {
		t.Fatalf("searching for them found %v", rows)
	}
	if m = key(m, keyEsc); m.settings == nil || m.settings.filter != "" {
		t.Fatal("the first esc did not clear the search")
	}
	if m = key(m, keyLeft); m.settings.tab != 1 {
		t.Fatalf("left from the first section went to %d", m.settings.tab)
	}
	if m = key(m, keyEsc); m.settings != nil {
		t.Fatal("esc did not close the settings")
	}
}

func TestContextSize(t *testing.T) {
	for n, want := range map[int]string{1_000_000: "1M", 1_048_576: "1M", 128_000: "128k", 393_216: "393.2k", 200_000: "200k", 512: "512"} {
		if got := contextSize(n); got != want {
			t.Errorf("contextSize(%d) = %q, want %q", n, got, want)
		}
	}
}
