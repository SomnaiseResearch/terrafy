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

	Primary, Secondary, Accent, Hot, Muted, Subtle, Surface color.Color
	Create, Update, Replace, Destroy, Read                  color.Color
	Critical, High, Medium, Low, Info                       color.Color
	Success, Warning, Error                                 color.Color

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
		if os.Getenv(brand.EnvVar("THEME")) == "light" {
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
		Primary: c(p.Primary), Secondary: c(p.Secondary), Accent: c(p.Accent), Hot: c(p.Hot), Muted: c(p.Muted), Subtle: c(p.Subtle), Surface: c(p.Surface),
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

// stops returns the brand gradient for the current background.
func (t *Theme) stops() []string {
	if t.Dark {
		return brand.Gradient
	}
	return brand.GradientLight
}

// GradientText colors text column by column along the brand gradient.
// Shadow characters (box drawing) get a darker shade of their column color.
func (t *Theme) GradientText(text string, width int) string {
	runes := []rune(text)
	if width < len(runes) {
		width = len(runes)
	}
	shade := 0.45
	if !t.Dark {
		shade = 0.75
	}
	var b strings.Builder
	for i, r := range runes {
		if r == ' ' {
			b.WriteRune(r)
			continue
		}
		hex := brand.GradientAt(t.stops(), float64(i)/float64(max(width-1, 1)))
		if strings.ContainsRune("╗╔╚╝═║╠╣╦╩╬", r) {
			hex = brand.Shade(hex, shade)
		}
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Render(string(r)))
	}
	return b.String()
}

// planetRows colors the planet mark from Glacier at the top to Magma at the bottom.
func (t *Theme) planetRows() []string {
	stops := t.stops()
	rev := make([]string, len(stops))
	for i, s := range stops {
		rev[len(stops)-1-i] = s
	}
	out := make([]string, len(brand.Planet))
	for i, row := range brand.Planet {
		hex := brand.GradientAt(rev, float64(i)/float64(len(brand.Planet)-1))
		out[i] = lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Render(row)
	}
	return out
}

// Logo renders the planet mark with the large wordmark when the terminal is
// wide enough, otherwise a compact version.
func Logo(width int) string {
	t := Current()
	planet := t.planetRows()
	tagline := t.Faint.Render(brand.Tagline + "  ·  " + versionLabel())
	bannerWidth := lipgloss.Width(brand.Banner[0])
	if width == 0 || width >= bannerWidth+len([]rune(brand.Planet[0]))+6 {
		var lines []string
		for i := range brand.Banner {
			lines = append(lines, planet[i]+"   "+t.GradientText(brand.Banner[i], bannerWidth))
		}
		pad := strings.Repeat(" ", len([]rune(brand.Planet[0]))+3)
		lines = append(lines, pad+tagline)
		return strings.Join(lines, "\n")
	}
	word := brand.Wordmark(brand.Name)
	w := lipgloss.Width(word[0])
	right := []string{"", t.GradientText(word[0], w), t.GradientText(word[1], w), "", tagline, ""}
	var lines []string
	for i := range planet {
		lines = append(lines, planet[i]+"  "+right[i])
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
