package tui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// pasteModel has a focused chat input, as a running session has.
func pasteModel() model {
	in := textarea.New()
	in.Focus()
	return model{tools: map[string]*toolView{}, width: 100, input: in}
}

func paste(m model, text string) model {
	tm, _ := m.Update(tea.PasteMsg{Content: text})
	return tm.(model)
}

func focusedField() textinput.Model {
	f := textinput.New()
	f.Focus()
	return f
}

// TestPasteGoesToTheOpenField: a terminal sends a paste as one message,
// not as key presses. It goes to the field that takes typing, never to
// the chat input behind a dialog: a key pasted into /settings ended up
// in the chat.
func TestPasteGoesToTheOpenField(t *testing.T) {
	m := pasteModel()
	m.settings = &settingsState{items: []setting{{label: "DeepSeek", secret: true}}, editing: true, input: focusedField()}
	m = paste(m, "sk-test-0123456789\n")
	if got := m.settings.input.Value(); got != "sk-test-0123456789" {
		t.Errorf("the key field holds %q", got)
	}
	if m.input.Value() != "" {
		t.Errorf("the chat input got the key: %q", m.input.Value())
	}

	m = pasteModel()
	m.settings = &settingsState{items: []setting{{label: "Mode"}}}
	if m = paste(m, "text"); m.input.Value() != "" {
		t.Error("a paste over the settings list reached the chat input")
	}

	m = pasteModel()
	m.approval = &approvalState{feedback: true, typed: "use "}
	if m = paste(m, "a private subnet\n"); m.approval.typed != "use a private subnet" || m.input.Value() != "" {
		t.Errorf("feedback %q, chat input %q", m.approval.typed, m.input.Value())
	}

	m = pasteModel()
	m.approval = &approvalState{confirm: true}
	if m = paste(m, "apply"); m.approval.typed != "" || m.input.Value() != "" {
		t.Error("a paste typed the confirmation of a dangerous action or reached the chat input")
	}

	m = pasteModel()
	m.question = &questionState{custom: true}
	if m = paste(m, "eu-central-1"); m.question.typed != "eu-central-1" || m.input.Value() != "" {
		t.Errorf("answer %q, chat input %q", m.question.typed, m.input.Value())
	}

	if m = paste(pasteModel(), "line one\nline two"); m.input.Value() != "line one\nline two" {
		t.Errorf("the chat input holds %q", m.input.Value())
	}
}

// TestEmptyKeyKeepsTheSavedKey: enter on an empty key field changes
// nothing. It used to delete the saved key and still say "saved".
func TestEmptyKeyKeepsTheSavedKey(t *testing.T) {
	saved := false
	m := pasteModel()
	m.settings = &settingsState{editing: true, input: focusedField(), items: []setting{{label: "DeepSeek", secret: true,
		set: func(*model, string) (string, any, error) { saved = true; return "", nil, nil }}}}
	tm, _ := m.settingsKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if saved {
		t.Fatal("enter on an empty key field saved the empty key")
	}
	if st := tm.(model).settings; st.editing || !strings.Contains(st.message, "unchanged") {
		t.Fatalf("editing %v, message %q", st.editing, st.message)
	}
}

// TestStartScreensTakeAPaste: the key screen and the model list at the
// first start take pasted text.
func TestStartScreensTakeAPaste(t *testing.T) {
	s := &secretInput{input: textinput.New()}
	s.Init()
	s.Update(tea.PasteMsg{Content: "sk-test-0123456789\n"})
	s.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if s.result != "sk-test-0123456789" {
		t.Errorf("the key screen saved %q", s.result)
	}
	p := newPicker("Model", "deepseek", nil, []pickOption{{"deepseek-flash", "deepseek-flash"}, {"deepseek-pro", "deepseek-pro"}})
	p.filterable = true
	pm, _ := p.Update(tea.PasteMsg{Content: "deepseek-pro\n"})
	if p = press(pm.(*picker), "enter"); p.result != "deepseek-pro" {
		t.Errorf("the model list picked %q", p.result)
	}
}
