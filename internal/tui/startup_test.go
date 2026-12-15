package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func press(p *picker, keys ...string) *picker {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		default:
			msg = tea.KeyPressMsg{Code: rune(k[0]), Text: k}
		}
		m, _ := p.Update(msg)
		p = m.(*picker)
	}
	return p
}

func TestPickerChoosesAndFilters(t *testing.T) {
	opts := []pickOption{{"Yes, I trust this folder", "yes"}, {"No, exit", "no"}}
	if p := press(newPicker("t", "", nil, opts), "enter"); p.result != "yes" {
		t.Fatalf("default choice %q", p.result)
	}
	if p := press(newPicker("t", "", nil, opts), "down", "enter"); p.result != "no" {
		t.Fatalf("second choice %q", p.result)
	}
	models := newPicker("Model", "openai", nil, []pickOption{{"gpt-5", "gpt-5"}, {"gpt-5-mini", "gpt-5-mini"}, {"o4", "o4"}})
	models.filterable, models.back = true, true
	if p := press(models, "m", "i", "n", "enter"); p.result != "gpt-5-mini" {
		t.Fatalf("filtered choice %q", p.result)
	}
	typed := newPicker("Model", "ollama", nil, nil)
	typed.filterable = true
	if p := press(typed, "q", "w", "e", "n", "enter"); p.result != "qwen" {
		t.Fatalf("typed model %q", p.result)
	}
	back := newPicker("Model", "x", nil, nil)
	back.back = true
	if p := press(back, "esc"); !errors.Is(p.err, errBack) {
		t.Fatalf("esc on a screen with back: %v", p.err)
	}
	if v := newPicker("Accessing workspace:", "~/x", []string{"Quick safety check"}, opts).View(); !v.AltScreen || !strings.Contains(v.Content, "Yes, I trust this folder") {
		t.Fatal("the trust screen is not a full screen with its options")
	}
}
