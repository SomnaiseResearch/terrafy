package tui

import (
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

// renderThought prints the model's reasoning as the settings ask: its
// first line (ctrl+o shows the rest), all of it, or nothing.
func (m model) renderThought(th string) string {
	switch m.app.Cfg.UI.ThinkingMode() {
	case "off":
		return ""
	case "full":
		return m.fullThought(th)
	}
	t := ui.Current()
	first := strings.TrimSpace(strings.SplitN(th, "\n", 2)[0])
	hint := ""
	if strings.Contains(strings.TrimSpace(th), "\n") || len(first) > m.width-24 {
		hint = "  ctrl+o shows all"
	}
	return t.Faint.Italic(true).Render("  ✻ "+clip(first, max(m.width-len(hint)-8, 20))) + t.Faint.Render(hint)
}

// fullThought renders reasoning in full, wrapped to the terminal.
func (m model) fullThought(th string) string {
	t := ui.Current()
	body := lipgloss.NewStyle().Width(max(m.width-6, 20)).Render(strings.TrimSpace(th))
	return t.Faint.Italic(true).Render("  ✻ " + strings.ReplaceAll(body, "\n", "\n    "))
}

// notifyText is what Terrafy writes to the terminal to call the user back:
// a desktop notification (OSC 9, which iTerm2, WezTerm, Ghostty, kitty,
// Windows Terminal and others show) and the bell, or the bell alone. It
// says nothing while the terminal is in front.
func notifyText(mode string, focused bool, msg string) string {
	if mode == "off" || focused {
		return ""
	}
	if mode == "bell" {
		return "\a"
	}
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, msg)
	return "\x1b]9;" + clean + "\x07\a"
}

func (m model) notify(msg string) tea.Cmd {
	if m.app == nil || m.app.Cfg == nil {
		return nil
	}
	if s := notifyText(m.app.Cfg.UI.NotifyMode(), m.focused, msg); s != "" {
		return tea.Raw(s)
	}
	return nil
}

// fileIndex lists the project's files for @ mentions, refreshed at most
// every 30 seconds.
type fileIndex struct {
	root  string
	files []string
	at    time.Time
}

// skipDirs are never listed: tool caches, version control, dependencies.
var skipDirs = map[string]bool{".git": true, ".terraform": true, ".terragrunt-cache": true, "node_modules": true, "vendor": true, ".terrafy": true, ".idea": true, ".vscode": true}

func (x *fileIndex) list() []string {
	if x == nil || x.root == "" {
		return nil
	}
	if x.files != nil && time.Since(x.at) < 30*time.Second {
		return x.files
	}
	var out []string
	_ = filepath.WalkDir(x.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != x.root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if len(out) >= 5000 {
			return filepath.SkipAll
		}
		if rel, err := filepath.Rel(x.root, p); err == nil {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	x.files, x.at = out, time.Now()
	return out
}

// atWord is the @ mention being typed at the end of the input, without
// the @; ok is false when the last word is not one.
func atWord(v string) (string, bool) {
	if strings.HasPrefix(v, "/") || strings.HasPrefix(v, "!") {
		return "", false
	}
	word := v[strings.LastIndexAny(v, " \n\t")+1:]
	if !strings.HasPrefix(word, "@") {
		return "", false
	}
	return word[1:], true
}

// fileSuggest lists the files that match the @ word: names that start
// with it first, then paths that start with it, then paths that contain
// it. Protected files (state, keys, .env) are never offered.
func (m model) fileSuggest() []string {
	q, ok := atWord(m.input.Value())
	if !ok || m.app == nil {
		return nil
	}
	q = strings.ToLower(q)
	var base, prefix, inside []string
	for _, f := range m.files.list() {
		if m.app.Perms != nil && m.app.Perms.IsProtected(filepath.Join(m.files.root, filepath.FromSlash(f))) {
			continue
		}
		lf := strings.ToLower(f)
		switch {
		case q == "" || strings.HasPrefix(lf, q):
			prefix = append(prefix, f)
		case strings.HasPrefix(strings.ToLower(path.Base(f)), q):
			base = append(base, f)
		case strings.Contains(lf, q):
			inside = append(inside, f)
		}
	}
	out := append(append(base, prefix...), inside...)
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

// acceptFile puts the chosen file into the input in place of the @ word.
func (m model) acceptFile() model {
	if len(m.fileMatches) == 0 {
		return m
	}
	v := m.input.Value()
	f := m.fileMatches[min(m.fileSel, len(m.fileMatches)-1)]
	m.input.SetValue(v[:strings.LastIndexAny(v, " \n\t")+1] + "@" + f + " ")
	m.input.CursorEnd()
	m.fileMatches, m.fileSel = nil, 0
	return m
}

// fileMenuView lists the matching files above the input, as the command
// menu does.
func (m model) fileMenuView(w int) string {
	t := ui.Current()
	q, _ := atWord(m.input.Value())
	sel := min(m.fileSel, len(m.fileMatches)-1)
	start := max(0, sel-menuRows+1)
	end := min(start+menuRows, len(m.fileMatches))
	var b strings.Builder
	for i := start; i < end; i++ {
		mark, style := "  ", lipgloss.NewStyle()
		if i == sel {
			mark, style = t.Fg(t.Primary).Bold(true).Render("❯ "), t.Fg(t.Primary).Bold(true)
		}
		b.WriteString(mark + style.Render("@") + highlightMatch(clip(m.fileMatches[i], w-6), strings.ToLower(q), style) + "\n")
	}
	if hidden := len(m.fileMatches) - (end - start); hidden > 0 {
		b.WriteString(t.Faint.Render("  ↑↓ more files · tab or enter takes one") + "\n")
	}
	return b.String()
}
