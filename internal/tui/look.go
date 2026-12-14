package tui

import (
	"fmt"
	"image/color"
	"regexp"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"

	"github.com/SomnaiseResearch/terra/internal/brand"
	"github.com/SomnaiseResearch/terra/internal/ui"
)

// toolLook is the visual identity of a tool: icon, color and the verb the
// live area shows while it runs.
type toolLook struct {
	icon  string
	color color.Color
	verb  string
}

func lookFor(name string) toolLook {
	t := ui.Current()
	switch name {
	case "read":
		return toolLook{"◇", t.Secondary, "Reading"}
	case "write":
		return toolLook{"✎", t.Accent, "Writing"}
	case "edit":
		return toolLook{"✎", t.Accent, "Editing"}
	case "glob", "grep", "ls":
		return toolLook{"◌", t.Muted, "Searching"}
	case "bash":
		return toolLook{"❯", t.Update, "Running"}
	case "tf_schema":
		return toolLook{"◈", t.Primary, "Grounding in the provider schema"}
	case "tf_docs", "tf_registry":
		return toolLook{"◈", t.Primary, "Reading provider docs"}
	case "tf_map":
		return toolLook{"◈", t.Primary, "Mapping the workspace"}
	case "tf_init":
		return toolLook{"◈", t.Primary, "Initializing"}
	case "tf_validate":
		return toolLook{"◈", t.Primary, "Validating"}
	case "tf_fmt":
		return toolLook{"◈", t.Primary, "Formatting"}
	case "tf_plan":
		return toolLook{"◈", t.Primary, "Planning"}
	case "tf_state":
		return toolLook{"◈", t.Primary, "Reading state"}
	case "tf_test":
		return toolLook{"◈", t.Primary, "Testing"}
	case "tf_apply":
		return toolLook{"◈", t.Destroy, "Applying"}
	case "scan", "tf_check":
		return toolLook{"◉", t.Hot, "Scanning"}
	case "sandbox", "sandbox_apply":
		return toolLook{"▣", t.Secondary, "Deploying to the sandbox"}
	case "cloud_context":
		return toolLook{"⊙", t.Secondary, "Reading the cloud"}
	case "web_fetch", "web_search":
		return toolLook{"⊕", t.Muted, "Browsing"}
	case "task":
		return toolLook{"↳", t.Accent, "Delegating"}
	case "todo_write":
		return toolLook{"☰", t.Muted, "Planning the work"}
	case "skill":
		return toolLook{"✦", t.Accent, "Loading a skill"}
	case "context":
		return toolLook{"⧖", t.Muted, "Tidying the context"}
	case "ask_user":
		return toolLook{"?", t.Accent, "Asking"}
	}
	if strings.HasPrefix(name, "mcp__") {
		return toolLook{"⊛", t.Secondary, "Calling " + strings.Split(strings.TrimPrefix(name, "mcp__"), "__")[0]}
	}
	return toolLook{"▸", t.Primary, "Working"}
}

// diffBG returns the background tints of added and removed lines.
func diffBG() (add, del color.Color) {
	if ui.Current().Dark {
		return lipgloss.Color("#0F2A1D"), lipgloss.Color("#33121C")
	}
	return lipgloss.Color("#E6F6EC"), lipgloss.Color("#FBE9EB")
}

var hunkRE = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// renderCodeDiff renders a unified diff as a card: line numbers, HCL
// highlighting and tinted added and removed lines.
func renderCodeDiff(d string, width, maxLines int) string {
	t := ui.Current()
	addBG, delBG := diffBG()
	lines := strings.Split(strings.TrimRight(d, "\n"), "\n")
	lexer := lexers.Get("terraform")
	if lexer == nil {
		lexer = lexers.Get("hcl")
	}
	inner := max(width-12, 20)
	var out []string
	oldN, newN, shown := 0, 0, 0
	for _, l := range lines {
		if strings.HasPrefix(l, "---") || strings.HasPrefix(l, "+++") {
			continue
		}
		if m := hunkRE.FindStringSubmatch(l); m != nil {
			oldN, _ = strconv.Atoi(m[1])
			newN, _ = strconv.Atoi(m[2])
			if shown > 0 {
				out = append(out, t.Faint.Render("     ⋮"))
			}
			continue
		}
		if shown >= maxLines {
			out = append(out, t.Faint.Render(fmt.Sprintf("     … %d more lines", countRemaining(lines, l))))
			break
		}
		var num, mark string
		var bg color.Color
		body := l
		switch {
		case strings.HasPrefix(l, "+"):
			num, mark, bg, body = strconv.Itoa(newN), "+", addBG, l[1:]
			newN++
		case strings.HasPrefix(l, "-"):
			num, mark, bg, body = strconv.Itoa(oldN), "-", delBG, l[1:]
			oldN++
		default:
			num, mark, body = strconv.Itoa(newN), " ", strings.TrimPrefix(l, " ")
			oldN++
			newN++
		}
		body = strings.ReplaceAll(body, "\t", "  ")
		if lipgloss.Width(body) > inner {
			body = clip(body, inner)
		}
		gutter := t.Faint.Render(fmt.Sprintf("%5s ", num))
		markStyle := t.Faint
		switch mark {
		case "+":
			markStyle = t.Fg(t.Create).Bold(true)
		case "-":
			markStyle = t.Fg(t.Destroy).Bold(true)
		}
		code := highlight(lexer, body, bg)
		pad := inner - lipgloss.Width(body)
		padding := strings.Repeat(" ", max(pad, 0))
		if bg != nil {
			markStyle = markStyle.Background(bg)
			padding = lipgloss.NewStyle().Background(bg).Render(padding)
		}
		out = append(out, gutter+markStyle.Render(mark+" ")+code+padding)
		shown++
	}
	return strings.Join(out, "\n")
}

func countRemaining(lines []string, from string) int {
	for i, l := range lines {
		if l == from {
			return len(lines) - i
		}
	}
	return 0
}

// highlight colors one line of HCL with the brand palette.
func highlight(lexer chroma.Lexer, line string, bg color.Color) string {
	t := ui.Current()
	base := lipgloss.NewStyle()
	if bg != nil {
		base = base.Background(bg)
	}
	if lexer == nil {
		return base.Render(line)
	}
	it, err := lexer.Tokenise(nil, line)
	if err != nil {
		return base.Render(line)
	}
	strColor := lipgloss.Color("#F0ABFC")
	if !t.Dark {
		strColor = lipgloss.Color("#A21CAF")
	}
	var b strings.Builder
	for tok := it(); tok != chroma.EOF; tok = it() {
		st := base
		switch {
		case tok.Type.InCategory(chroma.Keyword):
			st = st.Foreground(t.Primary).Bold(true)
		case tok.Type.InCategory(chroma.LiteralString):
			st = st.Foreground(strColor)
		case tok.Type.InCategory(chroma.LiteralNumber):
			st = st.Foreground(t.Update)
		case tok.Type.InCategory(chroma.Comment):
			st = st.Foreground(t.Muted).Italic(true)
		case tok.Type == chroma.NameAttribute || tok.Type == chroma.NameTag || tok.Type == chroma.NameVariable:
			st = st.Foreground(t.Secondary)
		}
		b.WriteString(st.Render(strings.TrimRight(tok.Value, "\n")))
	}
	return b.String()
}

// terraformingSpinner raises and lowers a small terrace in the brand
// gradient, a nod to the ziggurat in the logo.
func terraformingSpinner() spinner.Spinner {
	heights := [][]int{
		{0, 0, 0}, {1, 0, 0}, {2, 1, 0}, {3, 2, 1}, {4, 3, 2}, {5, 4, 3}, {6, 5, 4}, {7, 6, 5},
		{6, 7, 6}, {5, 6, 7}, {4, 5, 6}, {3, 4, 5}, {2, 3, 4}, {1, 2, 3}, {0, 1, 2}, {0, 0, 1},
	}
	blocks := []rune("▁▂▃▄▅▆▇█")
	t := ui.Current()
	stops := brand.Gradient
	if !t.Dark {
		stops = brand.GradientLight
	}
	frames := make([]string, 0, len(heights))
	for _, h := range heights {
		var b strings.Builder
		for i, v := range h {
			col := lipgloss.Color(brand.GradientAt(stops, float64(i)/2))
			b.WriteString(lipgloss.NewStyle().Foreground(col).Render(string(blocks[v])))
		}
		frames = append(frames, b.String())
	}
	return spinner.Spinner{Frames: frames, FPS: time.Second / 12}
}

// contextBar renders the context fill as a small meter.
func contextBar(pct int) string {
	t := ui.Current()
	const cells = 8
	filled := (pct*cells + 50) / 100
	if pct > 0 && filled == 0 {
		filled = 1
	}
	col := t.Primary
	switch {
	case pct >= 85:
		col = t.Error
	case pct >= 70:
		col = t.Warning
	}
	return t.Fg(col).Render(strings.Repeat("▰", min(filled, cells))) + t.Fg(t.Subtle).Render(strings.Repeat("▱", max(cells-filled, 0)))
}
