// Package ui holds the visual language shared by the TUI and the plain CLI
// output: brand colors, the logo and small renderers for badges and rules.
package ui

import (
	"image/color"
	"os"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"

	"github.com/SomnaiseResearch/terra/internal/brand"
	"github.com/SomnaiseResearch/terra/internal/buildinfo"
)

// Theme is a resolved set of colors and styles.
type Theme struct {
	Dark    bool
	Palette brand.Palette

	Primary, Secondary, Accent, Muted, Subtle, Surface color.Color
	Create, Update, Replace, Destroy, Read             color.Color
	Critical, High, Medium, Low, Info                  color.Color
	Success, Warning, Error                            color.Color

	Bold, Faint, Title, Code, Prompt lipgloss.Style
}

var (
	once    sync.Once
	current *Theme
)

// Current returns the theme for this terminal. name is "auto", "dark" or "light".
func Current() *Theme {
	once.Do(func() { current = New("auto") })
	return current
}

// SetTheme forces a theme by name.
func SetTheme(name string) { current = New(name) }

// New builds a theme.
func New(name string) *Theme {
	dark := true
	switch name {
	case "light":
		dark = false
	case "dark":
		dark = true
	default:
		if os.Getenv("TERRA_THEME") == "light" {
			dark = false
		} else if fi, err := os.Stdout.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			dark = lipgloss.HasDarkBackground(os.Stdin, os.Stdout)
		}
	}
	p := brand.Dark
	if !dark {
		p = brand.Light
	}
	c := lipgloss.Color
	t := &Theme{
		Dark: dark, Palette: p,
		Primary: c(p.Primary), Secondary: c(p.Secondary), Accent: c(p.Accent), Muted: c(p.Muted), Subtle: c(p.Subtle), Surface: c(p.Surface),
		Create: c(p.Create), Update: c(p.Update), Replace: c(p.Replace), Destroy: c(p.Destroy), Read: c(p.Read),
		Critical: c(p.Critical), High: c(p.High), Medium: c(p.Medium), Low: c(p.Low), Info: c(p.Info),
		Success: c(p.Success), Warning: c(p.Warning), Error: c(p.Error),
	}
	t.Bold = lipgloss.NewStyle().Bold(true)
	t.Faint = lipgloss.NewStyle().Foreground(t.Muted)
	t.Title = lipgloss.NewStyle().Bold(true).Foreground(t.Primary)
	t.Code = lipgloss.NewStyle().Foreground(t.Secondary)
	t.Prompt = lipgloss.NewStyle().Foreground(t.Primary).Bold(true)
	return t
}

// Fg returns a foreground style.
func (t *Theme) Fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// Severity returns the color of a finding severity.
func (t *Theme) Severity(s string) color.Color {
	switch strings.ToLower(s) {
	case "critical":
		return t.Critical
	case "high":
		return t.High
	case "medium":
		return t.Medium
	case "low":
		return t.Low
	}
	return t.Info
}

// Action returns the color of a plan action.
func (t *Theme) Action(a string) color.Color {
	switch a {
	case "create":
		return t.Create
	case "update":
		return t.Update
	case "replace", "create-before-destroy", "destroy-before-create":
		return t.Replace
	case "delete", "destroy":
		return t.Destroy
	case "read":
		return t.Read
	}
	return t.Muted
}

// Badge renders a small colored label.
func (t *Theme) Badge(text string, fg color.Color) string {
	return lipgloss.NewStyle().Foreground(fg).Bold(true).Render(text)
}

// Gradient colors each line of the given rows with consecutive gradient stops.
func Gradient(rows []string) []string {
	stops := []color.Color{}
	for _, s := range brand.Gradient {
		stops = append(stops, lipgloss.Color(s))
	}
	cols := lipgloss.Blend1D(max(len(rows), 2), stops...)
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = lipgloss.NewStyle().Foreground(cols[i]).Render(r)
	}
	return out
}

// HorizontalGradient colors each column of text along the brand gradient.
func HorizontalGradient(text string, width int) string {
	stops := []color.Color{}
	for _, s := range brand.Gradient {
		stops = append(stops, lipgloss.Color(s))
	}
	runes := []rune(text)
	if width < len(runes) {
		width = len(runes)
	}
	cols := lipgloss.Blend1D(max(width, 2), stops...)
	var b strings.Builder
	for i, r := range runes {
		if r == ' ' {
			b.WriteRune(r)
			continue
		}
		b.WriteString(lipgloss.NewStyle().Foreground(cols[i]).Render(string(r)))
	}
	return b.String()
}

// Logo renders the terraced-hill mark next to the wordmark and tagline.
func Logo() string {
	t := Current()
	mark := Gradient(brand.Mark[:])
	word := brand.Wordmark(brand.Name)
	w := lipgloss.Width(word[0])
	right := []string{
		HorizontalGradient(word[0], w),
		HorizontalGradient(word[1], w),
		t.Faint.Render(brand.Tagline + "  ·  " + versionLabel()),
	}
	var lines []string
	for i := range 3 {
		lines = append(lines, mark[i]+"   "+right[i])
	}
	return strings.Join(lines, "\n")
}

// Rule renders a thin horizontal line.
func (t *Theme) Rule(width int) string {
	if width <= 0 {
		width = 60
	}
	return t.Fg(t.Subtle).Render(strings.Repeat("─", width))
}

func versionLabel() string {
	v := buildinfo.Version
	if v == "" || v == "dev" {
		return "dev build"
	}
	return "v" + strings.TrimPrefix(v, "v")
}
