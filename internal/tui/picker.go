package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/llm/providers"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

// pickItem is one value of a selection list.
type pickItem struct{ value, label, desc string }

// pickerState is an open selection list: a command typed without its
// argument (/effort, /model, /mode) or a setting with fixed values. It
// takes the place of the input until a value is chosen or esc closes it.
type pickerState struct {
	title, note string
	items       []pickItem
	sel         int
	current     string
	// filterable lists take typed text as a filter (long lists such as
	// the models); the others pick with the digits 1 to 9.
	filterable bool
	filter     string
	// free lets enter take the typed text as the value when nothing
	// matches it: a model id the list does not know.
	free  bool
	apply func(m model, value string) (model, tea.Cmd)
}

// pickerRows is how many values a list shows at once.
const pickerRows = 10

// visible are the values that match the filter.
func (p *pickerState) visible() []pickItem {
	q := strings.ToLower(strings.TrimSpace(p.filter))
	if q == "" {
		return p.items
	}
	var out []pickItem
	for _, it := range p.items {
		if strings.Contains(strings.ToLower(it.label+" "+it.desc), q) {
			out = append(out, it)
		}
	}
	return out
}

func (m model) pickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p := m.picker
	items := p.visible()
	n := len(items)
	choose := func(v string) (tea.Model, tea.Cmd) {
		m.picker = nil
		return p.apply(m, v)
	}
	switch msg.String() {
	case "ctrl+c":
		m.picker = nil
		return m, nil
	case "esc":
		if p.filter != "" {
			p.filter, p.sel = "", 0
			return m, nil
		}
		m.picker = nil
		return m, nil
	case "up", "ctrl+p":
		if n > 0 {
			p.sel = (p.sel - 1 + n) % n
		}
		return m, nil
	case "down", "ctrl+n", "tab":
		if n > 0 {
			p.sel = (p.sel + 1) % n
		}
		return m, nil
	case "enter":
		if n > 0 {
			return choose(items[min(p.sel, n-1)].value)
		}
		if p.free && strings.TrimSpace(p.filter) != "" {
			return choose(strings.TrimSpace(p.filter))
		}
		return m, nil
	case "backspace":
		if r := []rune(p.filter); len(r) > 0 {
			p.filter, p.sel = string(r[:len(r)-1]), 0
		}
		return m, nil
	}
	if !p.filterable {
		switch t := msg.Text; {
		case len(t) == 1 && t[0] >= '1' && t[0] <= '9' && int(t[0]-'1') < n:
			return choose(items[t[0]-'1'].value)
		case t == "k":
			p.sel = (p.sel - 1 + n) % max(n, 1)
		case t == "j":
			p.sel = (p.sel + 1) % max(n, 1)
		}
		return m, nil
	}
	if msg.Text != "" {
		p.filter += msg.Text
		p.sel = 0
	}
	return m, nil
}

func (m model) pickerView(w int) string {
	t := ui.Current()
	p := m.picker
	var b strings.Builder
	b.WriteString(t.Fg(t.Primary).Render(strings.Repeat("─", w)) + "\n")
	b.WriteString(t.Fg(t.Primary).Bold(true).Render(p.title) + "\n")
	if p.note != "" {
		b.WriteString(t.Faint.Render(lipgloss.NewStyle().Width(w).Render(p.note)) + "\n")
	}
	if p.filterable {
		cursor := t.Fg(t.Primary).Render("▏")
		hint := ""
		if p.filter == "" {
			hint = t.Faint.Render("type to filter")
		}
		b.WriteString("\n" + t.Fg(t.Primary).Render("⌕ ") + p.filter + cursor + hint + "\n")
	}
	b.WriteString("\n")
	items := p.visible()
	if len(items) == 0 {
		if p.free && strings.TrimSpace(p.filter) != "" {
			b.WriteString("  " + t.Faint.Render("enter uses ") + t.Bold.Render(strings.TrimSpace(p.filter)) + "\n")
		} else {
			b.WriteString(t.Faint.Render("  nothing matches") + "\n")
		}
	}
	sel := min(p.sel, max(len(items)-1, 0))
	start := max(0, sel-pickerRows+1)
	end := min(len(items), start+pickerRows)
	col := 0
	for _, it := range items {
		col = max(col, lipgloss.Width(it.label))
	}
	col = min(col, max(w/2, 12))
	for i := start; i < end; i++ {
		it := items[i]
		num := "   "
		if !p.filterable && i < 9 {
			num = fmt.Sprintf("%d. ", i+1)
		}
		mark, labelStyle, descStyle := "  ", lipgloss.NewStyle(), t.Faint
		if i == sel {
			mark = t.Fg(t.Primary).Bold(true).Render("❯ ")
			labelStyle = t.Fg(t.Primary).Bold(true)
			descStyle = t.Fg(t.Primary)
		}
		label := clip(it.label, col)
		check := "  "
		if it.value == p.current {
			check = t.Fg(t.Success).Render(" ✓")
		}
		pad := strings.Repeat(" ", max(0, col-lipgloss.Width(label)))
		line := mark + t.Faint.Render(num) + labelStyle.Render(label) + check + pad
		if it.desc != "" {
			line += "  " + descStyle.Render(clip(it.desc, max(w-col-12, 10)))
		}
		b.WriteString(line + "\n")
	}
	if hidden := len(items) - (end - start); hidden > 0 {
		b.WriteString(t.Faint.Render(fmt.Sprintf("  ↑↓ %d more", hidden)) + "\n")
	}
	keys := "↑↓ choose · enter confirm · esc cancel"
	if !p.filterable {
		keys = "↑↓ or 1-9 choose · enter confirm · esc cancel"
	}
	b.WriteString("\n" + t.Faint.Render(keys) + "\n")
	return b.String()
}

// settingPicker opens the values of a setting as a selection list; the
// choice is applied and saved like a change in /settings.
func (m model) settingPicker(it setting) model {
	cur := it.get(&m)
	var items []pickItem
	sel := 0
	for i, c := range it.choices {
		items = append(items, pickItem{value: c, label: c, desc: it.desc[c]})
		if c == cur {
			sel = i
		}
	}
	note := it.about
	if note == "" {
		note = it.hint
	}
	m.picker = &pickerState{title: it.label, note: note, items: items, sel: sel, current: cur,
		apply: func(m model, v string) (model, tea.Cmd) { return m.settingChosen(it, v) }}
	return m
}

// settingChosen applies a value chosen in a list: the settings panel
// shows the result, a command prints it into the conversation.
func (m model) settingChosen(it setting, v string) (model, tea.Cmd) {
	msg := m.applySetting(it, v) + settingNote(it, v)
	if m.settings != nil {
		m.settings.message = msg
		m.settings.items = m.settingItems()
		return m, nil
	}
	return m, m.say("  " + msg)
}

// commandPicker opens the selection list of the setting a command changes
// (/effort, /mode, /target, ...).
func (m model) commandPicker(label string) (model, tea.Cmd) {
	for _, it := range m.settingItems() {
		if it.label == label {
			if label == "Model" {
				return m.modelPicker(it), nil
			}
			return m.settingPicker(it), nil
		}
	}
	return m, m.say(ui.Current().Fg(ui.Current().Error).Render("  no setting " + label))
}

// modelPicker lists the models of the providers that have a key, the
// current one first; any other provider/model id can be typed.
func (m model) modelPicker(it setting) model {
	cur := m.app.ModelKey
	var items []pickItem
	seen := map[string]bool{}
	add := func(key, desc string) {
		if key != "" && !seen[key] {
			seen[key] = true
			items = append(items, pickItem{value: key, label: key, desc: desc})
		}
	}
	p, id := llm.SplitModel(cur)
	add(cur, modelDesc(llm.LookupModel(p, id)))
	for _, a := range providers.Detect(m.app.Cfg) {
		if !a.Ready {
			continue
		}
		for _, mi := range llm.KnownModels(a.ID) {
			add(mi.Key(), modelDesc(mi))
		}
		// What the provider listed at start or in earlier runs.
		for _, mi := range llm.Listed(a.ID) {
			add(mi.Key(), modelDesc(llm.LookupModel(mi.Provider, mi.ID)))
		}
	}
	for _, id := range []string{"ollama", "lmstudio", "vllm"} {
		for _, mi := range llm.Listed(id) {
			add(mi.Key(), "local · "+modelDesc(llm.LookupModel(mi.Provider, mi.ID)))
		}
	}
	m.picker = &pickerState{title: "Model", items: items, current: cur, filterable: true, free: true,
		note:  "Models of the providers that have a key. Type to filter, or type any provider/model id; keys are in /settings.",
		apply: func(m model, v string) (model, tea.Cmd) { return m.settingChosen(it, v) }}
	return m
}

// modelDesc describes a model in one line: name, context and price.
func modelDesc(mi llm.ModelInfo) string {
	parts := []string{mi.Name}
	if mi.ContextWindow > 0 {
		parts = append(parts, contextSize(mi.ContextWindow)+" context")
	}
	if mi.PriceKnown && mi.InputPrice > 0 {
		parts = append(parts, fmt.Sprintf("$%g / $%g per million tokens", mi.InputPrice, mi.OutputPrice))
	}
	return strings.Join(parts, " · ")
}

// contextSize writes a window size the way models are described: 1M,
// 128k, 393.2k.
func contextSize(n int) string {
	short := func(v float64, unit string) string {
		return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.1f", v), "0"), ".") + unit
	}
	switch {
	case n >= 1_000_000:
		return short(float64(n)/1e6, "M")
	case n >= 1000:
		return short(float64(n)/1e3, "k")
	}
	return fmt.Sprint(n)
}
