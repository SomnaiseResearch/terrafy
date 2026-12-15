package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/permission"
)

func uiModel(t *testing.T) model {
	m := pasteModel()
	m.app = &app.App{Cfg: config.Defaults(), Home: t.TempDir()}
	m.screen = &screenState{}
	m.streaming, m.thinking = &strings.Builder{}, &strings.Builder{}
	m.focused = true
	return m
}

// TestReasoningModes: by default one line of the reasoning shows and
// ctrl+o prints the latest in full; full shows everything, off nothing.
func TestReasoningModes(t *testing.T) {
	think := func(m model) model {
		tm, _ := m.handleEvent(agent.Event{Kind: agent.EvThinkingDelta, Text: "Check the lock file first.\nThen the schema of aws_s3_bucket."})
		tm, _ = tm.(model).handleEvent(agent.Event{Kind: agent.EvAssistantDone})
		return tm.(model)
	}
	m := think(uiModel(t))
	out := strings.Join(m.outbox, "\n")
	if !strings.Contains(out, "Check the lock file first.") || strings.Contains(out, "aws_s3_bucket") || !strings.Contains(out, "ctrl+o") {
		t.Fatalf("one line: %q", out)
	}
	tm, _ := m.key(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if shown := strings.Join(tm.(model).screen.lines, "\n"); !strings.Contains(shown, "aws_s3_bucket") {
		t.Fatalf("ctrl+o did not show the reasoning: %q", shown)
	}
	full := uiModel(t)
	full.app.Cfg.UI.Thinking = "full"
	if out := strings.Join(think(full).outbox, "\n"); !strings.Contains(out, "aws_s3_bucket") {
		t.Fatalf("full: %q", out)
	}
	off := uiModel(t)
	off.app.Cfg.UI.Thinking = "off"
	if out := strings.Join(think(off).outbox, "\n"); strings.Contains(out, "✻") {
		t.Fatalf("off: %q", out)
	}
	old := config.UI{ShowThinking: false}
	if old.ThinkingMode() != "off" || (config.UI{ShowThinking: false, Thinking: "full"}).ThinkingMode() != "full" {
		t.Fatal("show_thinking and thinking do not combine")
	}
}

// TestNotifyText: nothing while the terminal is in front or when turned
// off; a desktop notification and the bell otherwise, without control
// characters from the message.
func TestNotifyText(t *testing.T) {
	if notifyText("auto", true, "done") != "" || notifyText("off", false, "done") != "" {
		t.Fatal("notified while in front or turned off")
	}
	if notifyText("bell", false, "done") != "\a" {
		t.Fatal("bell mode")
	}
	got := notifyText("auto", false, "done \x1b[31mred\x07")
	if !strings.HasPrefix(got, "\x1b]9;done [31mred") || strings.Count(got, "\x1b") != 1 || !strings.HasSuffix(got, "\x07\a") {
		t.Fatalf("auto: %q", got)
	}
}

// TestFileMention: typing @ lists the project's files, the typed part
// filters, tab takes one; state files and tool caches are never offered.
func TestFileMention(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"main.tf", "modules/net/variables.tf", "terraform.tfstate", ".terraform/providers/x.json", "README.md"} {
		p := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	perms, err := permission.New(permission.Config{ProtectedPaths: config.Defaults().Permissions.ProtectedPaths, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	m := uiModel(t)
	m.app.Root, m.app.Perms = root, perms
	m.files = &fileIndex{root: root}
	m.input.SetValue("look at @")
	all := m.fileSuggest()
	if !slices.Contains(all, "main.tf") || !slices.Contains(all, "modules/net/variables.tf") {
		t.Fatalf("files %v", all)
	}
	if slices.Contains(all, "terraform.tfstate") || slices.Contains(all, ".terraform/providers/x.json") {
		t.Fatalf("a state file or a cache is offered: %v", all)
	}
	m.input.SetValue("look at @vari")
	m.fileMatches = m.fileSuggest()
	if len(m.fileMatches) == 0 || m.fileMatches[0] != "modules/net/variables.tf" {
		t.Fatalf("filtered %v", m.fileMatches)
	}
	tm, _ := m.key(tea.KeyPressMsg{Code: tea.KeyTab})
	if v := tm.(model).input.Value(); v != "look at @modules/net/variables.tf " {
		t.Fatalf("tab gave %q", v)
	}
}
