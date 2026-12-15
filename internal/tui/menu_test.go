package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/SomnaiseResearch/terrafy/internal/app"
)

func commandNames(cs []command) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.name)
	}
	return out
}

// TestSuggestRanking: the exact name first, then names that start with
// the text, then names that contain it, as Claude Code lists them.
func TestSuggestRanking(t *testing.T) {
	got := commandNames(suggest("/mode", nil))
	if len(got) == 0 || got[0] != "mode" {
		t.Fatalf("/mode lists %v", got)
	}
	if i, j := slices.Index(got, "model"), slices.Index(got, "plan-mode"); i < 0 || j < 0 || i > j {
		t.Errorf("/mode: prefix and inner matches %v", got)
	}
	got = commandNames(suggest("/he", nil))
	if len(got) == 0 || got[0] != "help" || !slices.Contains(got, "theme") || !slices.Contains(got, "check") {
		t.Errorf("/he lists %v", got)
	}
	if n := len(suggest("/", nil)); n != len(commands) {
		t.Errorf("/ lists %d of %d commands", n, len(commands))
	}
}

// TestMenuArrowsAndTab: up and down move the choice in the open menu
// (they walked the prompt history before); tab completes the choice.
func TestMenuArrowsAndTab(t *testing.T) {
	m := pasteModel()
	m.app = &app.App{}
	press := func(msg tea.KeyPressMsg) {
		tm, _ := m.key(msg)
		m = tm.(model)
	}
	press(tea.KeyPressMsg{Code: '/', Text: "/"})
	if len(m.suggestion) != len(commands) {
		t.Fatalf("the menu lists %d commands", len(m.suggestion))
	}
	press(tea.KeyPressMsg{Code: tea.KeyDown})
	press(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.selected() != 2 {
		t.Fatalf("two downs chose %d", m.selected())
	}
	press(tea.KeyPressMsg{Code: tea.KeyUp})
	press(tea.KeyPressMsg{Code: tea.KeyTab})
	if v := m.input.Value(); v != "/"+commands[1].name+" " {
		t.Fatalf("tab completed %q", v)
	}
}

// TestMenuColumnsAlign: the descriptions start in one column whatever the
// arguments, the choice is marked, and hidden entries are counted.
func TestMenuColumnsAlign(t *testing.T) {
	m := pasteModel()
	m.input.SetValue("/")
	m.suggestion = suggest("/", nil)
	m.suggestSel = 1
	lines := strings.Split(strings.TrimRight(ansi.Strip(m.menuView(120)), "\n"), "\n")
	col := -1
	for i, l := range lines[:menuRows] {
		desc := m.suggestion[i].desc
		at := strings.Index(l, desc[:min(12, len(desc))])
		if at < 0 {
			t.Fatalf("row %d has no description: %q", i, l)
		}
		pos := len([]rune(l[:at]))
		if col == -1 {
			col = pos
		} else if pos != col {
			t.Errorf("row %d: description at column %d, not %d: %q", i, pos, col, l)
		}
	}
	if !strings.HasPrefix(lines[1], "❯ /model") {
		t.Errorf("the choice is not marked: %q", lines[1])
	}
	if len(lines) <= menuRows || !strings.Contains(lines[menuRows], "more") {
		t.Errorf("hidden entries are not counted: %q", lines[len(lines)-1])
	}
}
