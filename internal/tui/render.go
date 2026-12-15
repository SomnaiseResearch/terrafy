package tui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"strings"
	"time"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"charm.land/lipgloss/v2"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/permission"
	"github.com/SomnaiseResearch/terrafy/internal/sandbox"
	"github.com/SomnaiseResearch/terrafy/internal/scan"
	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
	"github.com/SomnaiseResearch/terrafy/internal/tftools"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

// markdown renders assistant text with brand colors.
type markdown struct {
	width int
	r     *glamour.TermRenderer
}

func strPtr(s string) *string { return &s }

func (md *markdown) render(text string, width int) string {
	if width < 20 {
		width = 80
	}
	if md.r == nil || md.width != width {
		t := ui.Current()
		var cfg ansi.StyleConfig
		if t.Dark {
			cfg = styles.DarkStyleConfig
		} else {
			cfg = styles.LightStyleConfig
		}
		p := t.Palette
		cfg.Document.Margin = nil
		cfg.Document.BlockPrefix = ""
		cfg.Document.BlockSuffix = ""
		cfg.Heading.Color = strPtr(p.Primary)
		cfg.H1.Color = strPtr(p.Primary)
		cfg.H1.BackgroundColor = nil
		cfg.H1.Prefix = "# "
		cfg.H2.Color = strPtr(p.Primary)
		cfg.H3.Color = strPtr(p.Accent)
		cfg.Link.Color = strPtr(p.Secondary)
		cfg.LinkText.Color = strPtr(p.Secondary)
		cfg.Code.Color = strPtr(p.Accent)
		cfg.Code.BackgroundColor = nil
		cfg.Code.Prefix = ""
		cfg.Code.Suffix = ""
		cfg.Item.BlockPrefix = "• "
		r, err := glamour.NewTermRenderer(glamour.WithStyles(cfg), glamour.WithWordWrap(width-2))
		if err != nil {
			return text
		}
		md.r, md.width = r, width
	}
	out, err := md.r.Render(text)
	if err != nil {
		return text
	}
	return strings.Trim(out, "\n")
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

func truncateLines(s string, n int) (string, int) {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) <= n {
		return strings.Join(lines, "\n"), 0
	}
	return strings.Join(lines[:n], "\n"), len(lines) - n
}

func clip(s string, w int) string {
	if w <= 4 {
		return s
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	r := []rune(s)
	if len(r) > w-1 {
		r = r[:w-1]
	}
	return string(r) + "…"
}

// renderDiff colors a unified diff.
func renderDiff(d string, max int) string {
	t := ui.Current()
	var out []string
	shown := 0
	lines := strings.Split(strings.TrimRight(d, "\n"), "\n")
	inHunk := false
	for _, l := range lines {
		switch {
		case !inHunk && (strings.HasPrefix(l, "---") || strings.HasPrefix(l, "+++")):
			// File headers only: inside a hunk, "+++x" is an added line "++x".
			continue
		case strings.HasPrefix(l, "@@"):
			inHunk = true
			out = append(out, t.Fg(t.Secondary).Faint(true).Render(l))
		case strings.HasPrefix(l, "+"):
			out = append(out, t.Fg(t.Create).Render(l))
		case strings.HasPrefix(l, "-"):
			out = append(out, t.Fg(t.Destroy).Render(l))
		default:
			out = append(out, t.Faint.Render(l))
		}
		shown++
		if shown >= max {
			if rest := len(lines) - shown - 2; rest > 0 {
				out = append(out, t.Faint.Render(moreLines(rest)))
			}
			break
		}
	}
	return strings.Join(out, "\n")
}

func toolTitle(ev agent.Event) string {
	if ev.Action != nil && ev.Action.Summary != "" {
		return ev.Action.Summary
	}
	return ev.ToolName
}

// renderToolEnd renders a finished tool call for the scrollback.
func renderToolEnd(ev agent.Event, width int, took time.Duration) string {
	t := ui.Current()
	res := ev.Result
	if res == nil {
		return ""
	}
	lk := lookFor(ev.ToolName)
	icon := t.Fg(lk.color).Render(lk.icon)
	if res.IsError {
		icon = t.Fg(t.Error).Render(lk.icon)
	}
	name := t.Bold.Render(ev.ToolName)
	dur := ""
	if took >= 500*time.Millisecond {
		dur = t.Faint.Render("  " + elapsedText(took))
	}
	title := clip(toolTitle(ev), width-len(ev.ToolName)-14)
	var b strings.Builder
	b.WriteString(icon + " " + name + " " + t.Faint.Render(title) + dur + "\n")
	// One line: an error's summary is often the whole message, which the
	// block below shows.
	summary := firstLine(res.Summary)
	if summary == "" {
		summary = firstLine(res.Content)
	}
	color := t.Muted
	if res.IsError {
		color = t.Error
	}
	b.WriteString(t.Faint.Render("  ⎿ ") + t.Fg(color).Render(clip(summary, width-6)))
	switch d := res.Display.(type) {
	case *tools.DiffDisplay:
		if d.Diff != "" {
			b.WriteString("\n" + renderCodeDiff(d.Diff, width, 40))
		}
	case *tools.CommandDisplay:
		out, more := truncateLines(strings.TrimSpace(d.Output), 6)
		if strings.TrimSpace(out) != "" && (res.IsError || ev.ToolName == "bash") {
			if len(strings.Split(strings.TrimSpace(d.Output), "\n")) > 6 {
				lines := strings.Split(strings.TrimSpace(d.Output), "\n")
				out = strings.Join(lines[len(lines)-6:], "\n")
				more = len(lines) - 6
			}
			b.WriteString("\n" + indent(t.Faint.Render(clipLines(out, width-6)), "    "))
			if more > 0 {
				b.WriteString("\n" + t.Faint.Render(fmt.Sprintf("    (%d earlier %s)", more, map[bool]string{true: "line", false: "lines"}[more == 1])))
			}
		}
	case *tools.TodoDisplay:
		b.WriteString("\n" + renderTodos(d.Items))
	case *tftools.PlanDisplay:
		b.WriteString("\n" + renderPlan(d, width))
	case *scan.Report:
		b.WriteString("\n" + renderScan(d, width))
	case *sandbox.Result:
		b.WriteString("\n" + renderSandbox(d, width))
	default:
		if res.IsError {
			body := strings.TrimSpace(res.Content)
			body = strings.TrimSpace(strings.TrimPrefix(body, summary))
			if body != "" {
				out, _ := truncateLines(body, 6)
				b.WriteString("\n" + indent(t.Fg(t.Error).Faint(true).Render(clipLines(out, width-6)), "    "))
			}
		}
	}
	return b.String()
}

func clipLines(s string, w int) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = clip(l, w)
	}
	return strings.Join(lines, "\n")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func renderTodos(items []tools.Todo) string {
	t := ui.Current()
	var lines []string
	for _, it := range items {
		switch it.Status {
		case "completed":
			lines = append(lines, "    "+t.Fg(t.Success).Render("✓ ")+t.Faint.Strikethrough(true).Render(it.Content))
		case "in_progress":
			lines = append(lines, "    "+t.Fg(t.Primary).Render("◐ ")+t.Bold.Render(it.Content))
		default:
			lines = append(lines, "    "+t.Faint.Render("○ "+it.Content))
		}
	}
	return strings.Join(lines, "\n")
}

func renderPlan(d *tftools.PlanDisplay, width int) string {
	t := ui.Current()
	a := d.Analysis
	if a == nil {
		return ""
	}
	counts := fmt.Sprintf("%s  %s  %s  %s",
		t.Fg(t.Create).Render(fmt.Sprintf("+%d create", a.Create)),
		t.Fg(t.Update).Render(fmt.Sprintf("~%d update", a.Update)),
		t.Fg(t.Replace).Render(fmt.Sprintf("±%d replace", a.Replace)),
		t.Fg(t.Destroy).Render(fmt.Sprintf("-%d destroy", a.Delete)))
	lines := []string{"    " + counts}
	if bar := blastBar(a.Create, a.Update, a.Replace, a.Delete, min(width-8, 48)); bar != "" {
		lines = append(lines, "    "+bar)
	}
	if c := d.Cost; c != nil && c.Diff != nil {
		color := t.Success
		if *c.Diff > 0 {
			color = t.Warning
		}
		line := fmt.Sprintf("%+.2f %s per month", *c.Diff, c.Currency)
		if c.Past != nil && c.Total != nil {
			line += fmt.Sprintf("  (%.2f to %.2f, Infracost)", *c.Past, *c.Total)
		}
		lines = append(lines, "    "+t.Fg(color).Render("$ "+line))
	}
	for i, c := range a.Changes {
		if i == 14 {
			lines = append(lines, t.Faint.Render(fmt.Sprintf("    … %d more changes", len(a.Changes)-14)))
			break
		}
		sym := map[string]string{"create": "+", "update": "~", "replace": "±", "delete": "-", "read": "<"}[c.Action]
		badge := ""
		switch c.Risk {
		case "critical":
			badge = " " + t.Badge("CRITICAL", t.Critical)
		case "high":
			badge = " " + t.Badge("HIGH", t.High)
		}
		line := "    " + t.Fg(t.Action(c.Action)).Render(sym+" "+c.Address) + badge
		lines = append(lines, clip(line, width+40))
		for _, n := range c.Notes {
			lines = append(lines, t.Faint.Render("        "+clip(n, width-10)))
		}
	}
	if len(a.MoveHints) > 0 {
		lines = append(lines, t.Fg(t.Warning).Render("    possible renames: add moved blocks to avoid destroy and create"))
	}
	if len(a.Drift) > 0 {
		lines = append(lines, t.Fg(t.Warning).Render(fmt.Sprintf("    drift: %d resources changed outside Terraform", len(a.Drift))))
	}
	return strings.Join(lines, "\n")
}

// blastBar draws the share of creates, updates, replaces and deletes as one
// bar, so a destructive plan is visible at a glance.
func blastBar(create, update, replace, del, width int) string {
	t := ui.Current()
	total := create + update + replace + del
	if total == 0 || width < 10 {
		return ""
	}
	parts := []struct {
		n int
		c color.Color
	}{{create, t.Create}, {update, t.Update}, {replace, t.Replace}, {del, t.Destroy}}
	var b strings.Builder
	used := 0
	for i, p := range parts {
		if p.n == 0 {
			continue
		}
		w := p.n * width / total
		if w == 0 {
			w = 1
		}
		if i == len(parts)-1 || used+w > width {
			w = max(width-used, 1)
		}
		used += w
		b.WriteString(t.Fg(p.c).Render(strings.Repeat("█", w)))
	}
	return b.String()
}

func renderScan(r *scan.Report, width int) string {
	t := ui.Current()
	var lines []string
	if len(r.Ran) > 0 {
		lines = append(lines, t.Faint.Render("    "+strings.Join(r.Ran, " · ")+"  ·  "+r.Duration.Round(100*time.Millisecond).String()))
	}
	for i, f := range r.Findings {
		if i == 10 {
			lines = append(lines, t.Faint.Render(fmt.Sprintf("    … %d more findings", len(r.Findings)-10)))
			break
		}
		loc := f.File
		if f.Line > 0 {
			loc = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		sev := t.Fg(t.Severity(f.Severity)).Bold(true).Render(fmt.Sprintf("%-8s", strings.ToUpper(f.Severity)))
		lines = append(lines, "    "+sev+" "+clip(f.Title, width-40)+t.Faint.Render("  "+loc))
	}
	return strings.Join(lines, "\n")
}

func renderSandbox(r *sandbox.Result, width int) string {
	t := ui.Current()
	var lines []string
	if r.Applied {
		lines = append(lines, "    "+t.Fg(t.Success).Render(fmt.Sprintf("applied %d resources on %s", len(r.Resources), r.Engine))+t.Faint.Render(fmt.Sprintf("  ·  account %s  ·  %s", r.Account, r.Duration.Round(time.Second))))
		for i, res := range r.Resources {
			if i == 8 {
				lines = append(lines, t.Faint.Render(fmt.Sprintf("      … %d more", len(r.Resources)-8)))
				break
			}
			lines = append(lines, "      "+t.Fg(t.Create).Render("+ "+res))
		}
		switch {
		case len(r.SecondPlan) > 0:
			lines = append(lines, "    "+t.Fg(t.Warning).Render(fmt.Sprintf("second plan not empty: %d change(s) on every plan", len(r.SecondPlan))))
			for i, c := range r.SecondPlan {
				if i == 5 {
					lines = append(lines, t.Faint.Render(fmt.Sprintf("      … %d more", len(r.SecondPlan)-5)))
					break
				}
				lines = append(lines, "      "+t.Fg(t.Update).Render("~ "+c.Address)+t.Faint.Render(" "+strings.Join(c.ChangedKeys, ", ")))
			}
		case r.SecondPlanChecked:
			lines = append(lines, t.Faint.Render("    second plan empty: the configuration converges"))
		}
		if r.Destroyed {
			lines = append(lines, t.Faint.Render("    destroyed again"))
		}
	} else {
		lines = append(lines, "    "+t.Fg(t.Error).Render(clip(r.Error, width-6)))
		for _, k := range r.KnownIssues {
			lines = append(lines, t.Fg(t.Warning).Render("    "+clip(k, width-6)))
		}
	}
	return strings.Join(lines, "\n")
}

// renderNotice renders an informational line.
func renderNotice(ev agent.Event) string {
	t := ui.Current()
	switch ev.Level {
	case agent.LevelWarn:
		return t.Fg(t.Warning).Render("  ! ") + ev.Text
	case agent.LevelError:
		return t.Fg(t.Error).Render("  ✗ ") + ev.Text
	}
	return t.Faint.Render("  · " + ev.Text)
}

// renderGoal shows the verdict of a goal check.
func renderGoal(ev agent.Event, width int) string {
	t := ui.Current()
	inner := max(min(width, 100)-6, 30)
	if ev.GoalAchieved {
		head := t.Fg(t.Success).Bold(true).Render("◎ Goal achieved")
		return "\n  " + head + "\n" + indent(lipgloss.NewStyle().Width(inner).Render(ev.Text), "    ") + "\n"
	}
	body := ev.Text
	if ev.GoalNext != "" {
		body += "\nNext: " + ev.GoalNext
	}
	// The last check has no next round: the agent stops after it.
	head := fmt.Sprintf("◎ Goal not achieved yet · round %d of %d", ev.GoalRound+1, ev.GoalMax)
	if ev.GoalRound >= ev.GoalMax {
		head = fmt.Sprintf("◎ Goal not achieved after %d rounds", ev.GoalMax)
		body += "\nSend /goal with the condition again to go on."
	}
	return "\n  " + t.Fg(t.Warning).Bold(true).Render(head) + "\n" + t.Faint.Render(indent(lipgloss.NewStyle().Width(inner).Render(body), "    ")) + "\n"
}

// inputSummary describes a pending tool call while its input streams.
func inputSummary(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "path", "dir", "type", "pattern", "query", "url", "op"} {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func modeBadge(mode string) string {
	t := ui.Current()
	switch mode {
	case "accept-edits":
		return t.Badge(" ACCEPT EDITS ", t.Accent)
	case "plan":
		return t.Badge(" PLAN MODE ", t.Secondary)
	case "auto":
		return t.Badge(" AUTO ", t.Warning)
	}
	return t.Badge(" NORMAL ", t.Primary)
}

// modeHelp says in one line what a permission mode does.
func modeHelp(mode permission.Mode) string {
	switch mode {
	case permission.ModeAcceptEdits:
		return "file edits run without asking; commands still ask"
	case permission.ModePlan:
		return "read only: Terrafy investigates and proposes a plan"
	case permission.ModeAuto:
		return "normal actions run without asking; dangerous ones still ask"
	}
	return "Terrafy asks before edits and commands"
}

func targetBadge(target string) string {
	t := ui.Current()
	switch target {
	case "cloud":
		return t.Badge("CLOUD", t.Destroy)
	case "none":
		return t.Badge("PLAN ONLY", t.Muted)
	}
	return t.Badge("SANDBOX", t.Create)
}

func compactTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

var _ = brand.Name

// previewText makes an approval preview safe to show: invisible
// characters and terminal control sequences become visible markers, so
// a command cannot hide what it runs from the person approving it.
func previewText(s string) string {
	s, _ = textsafe.Reveal(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			b.WriteString("^" + string(r^0x40))
		case r >= 0x80 && r < 0xa0:
			fmt.Fprintf(&b, "⟦U+%04X⟧", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// wrapLines breaks lines wider than w cells instead of cutting them off.
func wrapLines(s string, w int) string {
	if w < 10 {
		return s
	}
	var out []string
	for _, line := range strings.Split(s, "\n") {
		for lipgloss.Width(line) > w {
			cut, width := 0, 0
			for i, r := range line {
				rw := lipgloss.Width(string(r))
				if width+rw > w {
					cut = i
					break
				}
				width += rw
			}
			if cut == 0 {
				break
			}
			out = append(out, line[:cut])
			line = line[cut:]
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// renderCommandEnd shows the result of a tool the user ran with a command
// (/check, /map, /sandbox status): the line the agent's calls show and,
// for results without their own view, the text itself.
func renderCommandEnd(ev agent.Event, width int) string {
	out := renderToolEnd(ev, width, 0)
	res := ev.Result
	if res != nil && res.IsError {
		return renderCommandError(out, res)
	}
	if res == nil || res.Display != nil {
		return out
	}
	body := strings.TrimSpace(res.Content)
	if ev.ToolName == "tf_check" {
		body = strings.TrimSpace(tftools.UserReport(body))
	}
	if body == "" || body == strings.TrimSpace(res.Summary) {
		return out
	}
	body, more := truncateLines(body, 60)
	if more > 0 {
		body += "\n" + fmt.Sprintf("… %d more lines", more)
	}
	// println wraps long lines between words and keeps their indent.
	return out + "\n" + indent(body, "    ")
}

// renderCommandError shows the whole error of a command the user ran; the
// one-line summary the agent's calls show cut the reason off.
func renderCommandError(out string, res *tools.Result) string {
	t := ui.Current()
	body := strings.TrimSpace(res.Content)
	if body == "" {
		body = strings.TrimSpace(res.Summary)
	}
	if body == "" {
		return out
	}
	body, more := truncateLines(body, 20)
	if more > 0 {
		body += fmt.Sprintf("\n… %d more lines", more)
	}
	head, _, _ := strings.Cut(out, "\n")
	var b strings.Builder
	b.WriteString(head)
	for i, line := range strings.Split(body, "\n") {
		lead := "    "
		if i == 0 {
			lead = "  " + t.Faint.Render("⎿") + " "
		}
		// The plain spaces in front keep the indent when println wraps.
		b.WriteString("\n" + lead + t.Fg(t.Error).Render(line))
	}
	return b.String()
}
