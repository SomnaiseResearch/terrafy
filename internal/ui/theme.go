// Package ui holds the visual language shared by the TUI and the plain CLI
// output: brand colors, the logo and small renderers for badges and rules.
package ui

import (
	"image/color"
	"os"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/buildinfo"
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
	// autoDark is the background found the first time; auto uses it again
	// instead of asking the terminal while a program reads the keyboard.
	autoDark *bool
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
		switch os.Getenv(brand.EnvVar("THEME")) {
		case "light":
			dark = false
		case "dark":
			dark = true
		default:
			switch {
			case autoDark != nil:
				dark = *autoDark
			default:
				if fi, err := os.Stdout.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
					dark = lipgloss.HasDarkBackground(os.Stdin, os.Stdout)
					found := dark
					autoDark = &found
				}
			}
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

// PixelRows renders a pixel grid with half blocks: each terminal cell shows
// two vertical pixels, the upper as foreground and the lower as background.
func PixelRows(g [][]string) []string {
	var out []string
	for y := 0; y < len(g); y += 2 {
		var b strings.Builder
		for x := range g[y] {
			top := g[y][x]
			bottom := ""
			if y+1 < len(g) {
				bottom = g[y+1][x]
			}
			switch {
			case top != "" && bottom != "":
				b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(top)).Background(lipgloss.Color(bottom)).Render("▀"))
			case top != "":
				b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(top)).Render("▀"))
			case bottom != "":
				b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(bottom)).Render("▄"))
			default:
				b.WriteByte(' ')
			}
		}
		out = append(out, b.String())
	}
	return out
}

// Mark returns the terminal mark rows.
func (t *Theme) Mark() []string { return PixelRows(brand.MarkPixels(t.Dark)) }

// Logo renders the mark with the large wordmark when the terminal is wide
// enough, otherwise with the compact wordmark.
func Logo(width int) string {
	t := Current()
	mark := t.Mark()
	markW := lipgloss.Width(mark[0])
	tagline := t.Faint.Render(brand.Tagline + "  ·  " + versionLabel())
	bannerWidth := lipgloss.Width(brand.Banner[0])
	if width == 0 || width >= bannerWidth+markW+5 {
		var lines []string
		for i := range brand.Banner {
			m := strings.Repeat(" ", markW)
			if i < len(mark) {
				m = mark[i]
			}
			lines = append(lines, m+"   "+t.GradientText(brand.Banner[i], bannerWidth))
		}
		lines = append(lines, strings.Repeat(" ", markW+3)+tagline)
		return strings.Join(lines, "\n")
	}
	word := brand.Wordmark(brand.Name)
	w := lipgloss.Width(word[0])
	right := []string{"", "", t.GradientText(word[0], w), t.GradientText(word[1], w), tagline, ""}
	var lines []string
	for i := range mark {
		lines = append(lines, mark[i]+"  "+right[min(i, len(right)-1)])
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

// VersionLabel is the version shown in the interface.
func VersionLabel() string { return versionLabel() }

func versionLabel() string {
	v := buildinfo.Version
	if v == "" || v == "dev" {
		return "dev build"
	}
	return "v" + strings.TrimPrefix(v, "v")
}
