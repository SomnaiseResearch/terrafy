package tui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/textsafe"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

// assistantBlock marks the start of an assistant message with the brand
// diamond and indents the rest under it.
func assistantBlock(rendered string) string {
	t := ui.Current()
	lines := strings.Split(strings.TrimRight(rendered, "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	if len(lines) == 0 {
		return ""
	}
	for i, l := range lines {
		l = strings.TrimPrefix(l, "  ")
		if i == 0 {
			lines[i] = t.Fg(t.Primary).Render("◆ ") + l
		} else {
			lines[i] = "  " + l
		}
	}
	return strings.Join(lines, "\n")
}

// elapsedText formats a duration for humans: 850ms, 4.2s, 3m 10s.
func elapsedText(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < 10*time.Second:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// gradientWord renders a word with a slowly moving brand gradient, so the
// live line shimmers while Terrafy works.
func gradientWord(word string) string {
	t := ui.Current()
	stops := brand.Gradient
	if !t.Dark {
		stops = brand.GradientLight
	}
	phase := float64(time.Now().UnixMilli()%2400) / 2400
	runes := []rune(word)
	var b strings.Builder
	for i, r := range runes {
		pos := float64(i)/float64(max(len(runes)*2, 1)) + phase
		pos -= float64(int(pos))
		// Mirror so the gradient flows back and forth without a seam.
		if pos > 0.5 {
			pos = 1 - pos
		}
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(brand.GradientAt(stops, pos*2))).Bold(true).Render(string(r)))
	}
	return b.String()
}

var gateOrder = []string{"schema", "validate", "plan", "structure", "scan", "deploy"}

func stageMark(status string, spin string) string {
	t := ui.Current()
	switch status {
	case "pass":
		return t.Fg(t.Success).Render("✓")
	case "fail":
		return t.Fg(t.Error).Render("✗")
	case "skip":
		return t.Faint.Render("–")
	case "note":
		return t.Fg(t.Warning).Render("•")
	case "running":
		return spin
	}
	return t.Faint.Render("○")
}

func stageChips(stages []gateStageView, spin string) string {
	t := ui.Current()
	byName := map[string]gateStageView{}
	for _, s := range stages {
		byName[s.name] = s
	}
	var chips []string
	for _, name := range gateOrder {
		s, ok := byName[name]
		if !ok && name == "deploy" {
			continue // optional stage, off by default
		}
		label := name
		if ok && s.status == "running" && s.detail != "" && name == "scan" {
			label += " " + t.Faint.Render("("+s.detail+")")
		}
		style := t.Faint
		if ok && s.status != "" {
			style = lipgloss.NewStyle()
		}
		chips = append(chips, stageMark(s.status, spin)+" "+style.Render(label))
	}
	return strings.Join(chips, "  ")
}

// gateLadder is the live view of a running quality gate.
func (m model) gateLadder() string {
	t := ui.Current()
	return m.spin.View() + " " + t.Fg(t.Primary).Bold(true).Render("◈ Quality gate") + "   " + stageChips(m.gate, m.spin.View())
}

// renderGateCard is the scrollback summary of a finished gate.
func renderGateCard(stages []gateStageView, done agent.Event) string {
	t := ui.Current()
	var head string
	if done.GateStatus == "pass" {
		head = t.Fg(t.Success).Bold(true).Render("◈ Quality gate passed") + t.Faint.Render(" · "+done.Text)
	} else {
		head = t.Fg(t.Warning).Bold(true).Render("◈ Quality gate") + t.Fg(t.Warning).Render(" · "+done.Text)
	}
	var notes []string
	for _, s := range stages {
		if s.status == "running" || s.detail == "" || strings.HasPrefix(s.detail, "0 ") {
			continue
		}
		if s.status == "fail" || s.status == "note" || s.status == "skip" || s.name == "scan" {
			notes = append(notes, s.name+": "+s.detail)
		}
	}
	line := head + "   " + stageChips(stages, "")
	if len(notes) > 0 {
		line += "\n  " + t.Faint.Render(strings.Join(notes, " · "))
	}
	return line
}

// workspaceLine summarizes the Terraform code of the project for the
// welcome screen: modules, resources and the providers with their versions.
func workspaceLine(root string) string {
	t := ui.Current()
	ws, err := terraform.Scan(root)
	if err != nil || len(ws.Modules) == 0 {
		return t.Faint.Render("no Terraform files yet, describe what to build")
	}
	roots, children, resources := 0, 0, 0
	providers := map[string]string{}
	for _, m := range ws.Modules {
		if m.Root && len(m.UsedBy) == 0 {
			roots++
		} else {
			children++
		}
		resources += len(m.Resources)
		for addr, v := range m.Locked {
			providers[strings.TrimPrefix(addr, "registry.terraform.io/")] = v
		}
		for name, req := range m.RequiredProviders {
			key := req.Source
			if key == "" {
				key = name
			}
			if _, ok := providers[key]; !ok {
				providers[key] = req.Version
			}
		}
	}
	var ps []string
	for p, v := range providers {
		p = strings.TrimPrefix(p, "hashicorp/")
		if v != "" {
			p += " " + t.Faint.Render(v)
		}
		ps = append(ps, p)
	}
	sort.Strings(ps)
	s := fmt.Sprintf("%d root · %s · %s", roots, plural(children, "child module"), plural(resources, "resource"))
	if len(ps) > 0 {
		if len(ps) > 4 {
			ps = append(ps[:4], fmt.Sprintf("+%d", len(ps)-4))
		}
		s += t.Faint.Render("  ·  ") + strings.Join(ps, t.Faint.Render(", "))
	}
	return s
}

var mentionRE = regexp.MustCompile(`(?:^|\s)@([^\s]+)`)

// attachMentions appends the content of files mentioned as @path to the
// prompt. Protected paths (state, credentials) and large or binary files
// are skipped.
func attachMentions(text, workDir string, protected func(string) bool) (string, []string) {
	var attached []string
	var b strings.Builder
	b.WriteString(text)
	for _, m := range mentionRE.FindAllStringSubmatch(text, 10) {
		rel := strings.TrimRight(m[1], ".,;:!?)")
		abs := rel
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(workDir, rel)
		}
		st, err := os.Stat(abs)
		if err != nil || st.IsDir() || st.Size() > 200_000 || (protected != nil && protected(abs)) {
			continue
		}
		data, err := os.ReadFile(abs)
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		content, _ := textsafe.Reveal(string(data))
		fmt.Fprintf(&b, "\n\n<file path=%q>\n%s\n</file>", rel, strings.TrimRight(content, "\n"))
		attached = append(attached, rel)
	}
	return b.String(), attached
}

// sessionSummary is printed when the interface closes.
func (m model) sessionSummary() string {
	t := ui.Current()
	a := m.app
	usage, cost, _ := a.Agent.Usage()
	parts := []string{elapsedText(time.Since(a.Started))}
	if n := a.Agent.Requests(); n > 0 {
		parts = append(parts, fmt.Sprintf("%d requests", n))
	}
	in := usage.InputTokens + usage.CacheReadTokens + usage.CacheWriteTokens
	if in > 0 {
		tok := fmt.Sprintf("↑ %s", compactTokens(in))
		if usage.CacheReadTokens > 0 {
			tok += fmt.Sprintf(" (%d%% cached)", usage.CacheReadTokens*100/in)
		}
		tok += fmt.Sprintf(" ↓ %s", compactTokens(usage.OutputTokens))
		parts = append(parts, tok)
	}
	if a.Model.PriceKnown && cost > 0 {
		parts = append(parts, fmt.Sprintf("$%.2f", cost))
	}
	var b strings.Builder
	b.WriteString("\n" + t.Fg(t.Primary).Render("◆ ") + t.Bold.Render("Session") + t.Faint.Render("  "+strings.Join(parts, "  ·  ")) + "\n")
	b.WriteString(t.Faint.Render(fmt.Sprintf("  Resume with %s -r %s", brand.Binary, a.Session.ID)))
	return b.String()
}

// plural writes a count with its noun: 1 resource, 2 resources.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
