// Package brand holds every user-visible name, color and glyph of the product.
//
// The product is called Terrafy. Renaming it means changing the
// constants in this file (and the Go module path), nothing else: all other
// packages read names, directories and environment prefixes from here.
package brand

import "strings"

const (
	// Name is the product name as shown to users.
	Name = "Terrafy"
	// Binary is the executable name.
	Binary = "terrafy"
	// Tagline is the one-line description shown under the logo.
	Tagline = "the terraform coding agent"
	// Org is the organization that publishes the project.
	Org = "Somnaise Research"
	// RepoURL is the canonical source repository.
	RepoURL = "https://github.com/SomnaiseResearch/terrafy"

	// HomeDirName is the per-user state directory inside $HOME.
	HomeDirName = ".terrafy"
	// ProjectDirName is the per-project configuration directory.
	ProjectDirName = ".terrafy"
	// ProjectFile is the project memory file read into every session.
	ProjectFile = "TERRAFY.md"
	// EnvPrefix prefixes every environment variable the CLI reads.
	EnvPrefix = "TERRAFY_"
)

// Brand colors: a violet family close to the Terraform world, with a cyan
// spark for the agent. The mark is a terraced stack of infrastructure
// layers (terra + form) with the spark on top.
const (
	Violet = "#7C3AED"
	Purple = "#A855F7"
	Orchid = "#D946EF"
	Pink   = "#F472B6"
	Spark  = "#22D3EE"
	Void   = "#0C0716" // backgrounds
	Nebula = "#17121F" // panels
	Dusk   = "#2E2640" // borders
	Mist   = "#8B86A3" // secondary text
	Fog    = "#EDE9FE" // text on dark
)

// Gradient is the brand gradient for dark backgrounds, left to right.
var Gradient = []string{Violet, Purple, Orchid, Pink}

// GradientLight is the brand gradient for light backgrounds.
var GradientLight = []string{"#5B21B6", "#7E22CE", "#A21CAF", "#BE185D"}

// Palette is the color system of the interface. Values are hex strings so
// terminal renderers and the SVG generator share them.
type Palette struct {
	Primary   string // brand violet: prompt, titles, progress
	Secondary string // spark cyan: links, info
	Accent    string // orchid: highlights
	Hot       string // pink: emphasis
	Muted     string // secondary text
	Subtle    string // borders and rules
	Surface   string // panels and badges

	Create  string // plan action colors
	Update  string
	Replace string
	Destroy string
	Read    string

	Critical string // finding severities
	High     string
	Medium   string
	Low      string
	Info     string

	Success string
	Warning string
	Error   string
}

// Dark is the palette for dark terminal backgrounds.
var Dark = Palette{
	Primary:   "#A78BFA",
	Secondary: Spark,
	Accent:    "#E879F9",
	Hot:       Pink,
	Muted:     Mist,
	Subtle:    Dusk,
	Surface:   Nebula,

	Create:  "#4ADE80",
	Update:  "#FBBF24",
	Replace: Pink,
	Destroy: "#F87171",
	Read:    Spark,

	Critical: "#FF3D6E",
	High:     "#F87171",
	Medium:   "#FBBF24",
	Low:      Spark,
	Info:     Mist,

	Success: "#4ADE80",
	Warning: "#FBBF24",
	Error:   "#F87171",
}

// Light is the palette for light terminal backgrounds.
var Light = Palette{
	Primary:   "#6D28D9",
	Secondary: "#0E7490",
	Accent:    "#A21CAF",
	Hot:       "#BE185D",
	Muted:     "#6B6580",
	Subtle:    "#D9D3E8",
	Surface:   "#F3F0FA",

	Create:  "#15803D",
	Update:  "#A16207",
	Replace: "#BE185D",
	Destroy: "#B91C1C",
	Read:    "#0E7490",

	Critical: "#BE123C",
	High:     "#B91C1C",
	Medium:   "#A16207",
	Low:      "#0E7490",
	Info:     "#6B6580",

	Success: "#15803D",
	Warning: "#A16207",
	Error:   "#B91C1C",
}

// Slab is one layer of the mark.
type Slab struct {
	Width int
	Color string
	Side  int // pixel rows of the side face
}

// MarkSlabs are the terraces of the mark, top first.
func MarkSlabs(dark bool) []Slab {
	if dark {
		return []Slab{{6, Orchid, 2}, {12, "#9333EA", 2}, {18, "#6D28D9", 3}}
	}
	return []Slab{{6, "#A21CAF", 2}, {12, "#7E22CE", 2}, {18, "#5B21B6", 3}}
}

// MarkPixels draws the terminal mark as a pixel grid of hex colors ("" is
// transparent): a cyan caret (the agent's spark and prompt) on a terraced
// stack, each terrace with a lit top edge, a lit left and a shaded right side.
func MarkPixels(dark bool) [][]string {
	const w = 18
	spark := Spark
	if !dark {
		spark = "#0891B2"
	}
	c := w / 2
	row := func() []string { return make([]string, w) }
	var g [][]string
	r0, r1 := row(), row()
	r0[c-1], r0[c] = spark, spark
	r1[c-2], r1[c+1] = spark, spark
	g = append(g, r0, r1)
	for _, s := range MarkSlabs(dark) {
		x0 := (w - s.Width) / 2
		x1 := x0 + s.Width
		top := row()
		for x := x0; x < x1; x++ {
			top[x] = Tint(s.Color, 0.35)
		}
		g = append(g, top)
		split := x0 + s.Width*55/100
		for i := 0; i < s.Side; i++ {
			side := row()
			for x := x0; x < x1; x++ {
				if x < split {
					side[x] = s.Color
				} else {
					side[x] = Shade(s.Color, 0.6)
				}
			}
			g = append(g, side)
		}
	}
	return g
}

// Banner is the large wordmark in the ANSI Shadow figlet font. Full blocks
// carry the gradient, box drawing characters form the shadow. Regenerate it
// with `figlet -f "ANSI Shadow"` when the product is renamed.
var Banner = [6]string{
	"████████╗███████╗██████╗ ██████╗  █████╗ ███████╗██╗   ██╗",
	"╚══██╔══╝██╔════╝██╔══██╗██╔══██╗██╔══██╗██╔════╝╚██╗ ██╔╝",
	"   ██║   █████╗  ██████╔╝██████╔╝███████║█████╗   ╚████╔╝ ",
	"   ██║   ██╔══╝  ██╔══██╗██╔══██╗██╔══██║██╔══╝    ╚██╔╝  ",
	"   ██║   ███████╗██║  ██║██║  ██║██║  ██║██║        ██║   ",
	"   ╚═╝   ╚══════╝╚═╝  ╚═╝╚═╝  ╚═╝╚═╝  ╚═╝╚═╝        ╚═╝   ",
}

// GradientAt returns the hex color at position t (0..1) of a gradient,
// interpolating linearly in RGB.
func GradientAt(stops []string, t float64) string {
	if len(stops) == 0 {
		return Violet
	}
	if len(stops) == 1 || t <= 0 {
		return stops[0]
	}
	if t >= 1 {
		return stops[len(stops)-1]
	}
	pos := t * float64(len(stops)-1)
	i := int(pos)
	f := pos - float64(i)
	a, b := hexRGB(stops[i]), hexRGB(stops[i+1])
	var c [3]float64
	for k := range 3 {
		c[k] = a[k] + (b[k]-a[k])*f
	}
	return rgbHex(c)
}

// Tint mixes a color with white by f (0..1), used for lit faces.
func Tint(hex string, f float64) string {
	c := hexRGB(hex)
	for k := range 3 {
		c[k] += (255 - c[k]) * f
	}
	return rgbHex(c)
}

// Shade scales a color's brightness by f (0..1), used for shadows.
func Shade(hex string, f float64) string {
	c := hexRGB(hex)
	for k := range 3 {
		c[k] *= f
	}
	return rgbHex(c)
}

func hexRGB(h string) [3]float64 {
	h = strings.TrimPrefix(h, "#")
	var out [3]float64
	if len(h) != 6 {
		return out
	}
	for k := range 3 {
		var v int
		for _, ch := range h[k*2 : k*2+2] {
			v *= 16
			switch {
			case ch >= '0' && ch <= '9':
				v += int(ch - '0')
			case ch >= 'a' && ch <= 'f':
				v += int(ch-'a') + 10
			case ch >= 'A' && ch <= 'F':
				v += int(ch-'A') + 10
			}
		}
		out[k] = float64(v)
	}
	return out
}

func rgbHex(c [3]float64) string {
	const digits = "0123456789ABCDEF"
	b := []byte{'#'}
	for k := range 3 {
		v := int(c[k] + 0.5)
		v = max(0, min(255, v))
		b = append(b, digits[v>>4], digits[v&15])
	}
	return string(b)
}

// glyphs is a compact two-line block font for narrow terminals. Each entry holds the top and bottom row of
// one character; widths vary per glyph.
var glyphs = map[rune][2]string{
	'A': {"▄▀█", "█▀█"},
	'B': {"█▄▄", "█▄█"},
	'C': {"█▀▀", "█▄▄"},
	'D': {"█▀▄", "█▄▀"},
	'E': {"█▀▀", "██▄"},
	'F': {"█▀▀", "█▀ "},
	'G': {"█▀▀", "█▄█"},
	'H': {"█ █", "█▀█"},
	'I': {"█", "█"},
	'J': {"  █", "█▄█"},
	'K': {"█▄▀", "█ █"},
	'L': {"█  ", "█▄▄"},
	'M': {"█▀▄▀█", "█ ▀ █"},
	'N': {"█▄ █", "█ ▀█"},
	'O': {"█▀█", "█▄█"},
	'P': {"█▀█", "█▀▀"},
	'Q': {"█▀█", "▀▀█"},
	'R': {"█▀█", "█▀▄"},
	'S': {"█▀", "▄█"},
	'T': {"▀█▀", " █ "},
	'U': {"█ █", "█▄█"},
	'V': {"█ █", "▀▄▀"},
	'W': {"█ █ █", "▀▄▀▄▀"},
	'X': {"▀▄▀", "█ █"},
	'Y': {"█▄█", " █ "},
	'Z': {"▀█", "█▄"},
	'0': {"█▀█", "█▄█"},
	'1': {"▄█", " █"},
	'2': {"▀█", "█▄"},
	'3': {"▀▀█", "▄██"},
	'4': {"█ █", "▀▀█"},
	'5': {"█▀", "▄█"},
	'6': {"█▄▄", "█▄█"},
	'7': {"▀▀█", "  █"},
	'8': {"█▄█", "█▄█"},
	'9': {"█▀█", "▀▀█"},
	' ': {" ", " "},
	'-': {"  ", "▀▀"},
}

// Wordmark renders text in the block font and returns the two rows.
// Unknown characters are skipped, so any product name renders.
func Wordmark(text string) [2]string {
	var top, bottom []string
	for _, r := range strings.ToUpper(text) {
		g, ok := glyphs[r]
		if !ok {
			continue
		}
		top = append(top, g[0])
		bottom = append(bottom, g[1])
	}
	return [2]string{strings.Join(top, " "), strings.Join(bottom, " ")}
}

// EnvVar returns the full name of a product environment variable.
func EnvVar(name string) string {
	return EnvPrefix + name
}
