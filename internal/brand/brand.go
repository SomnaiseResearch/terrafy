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
	RepoURL = "https://github.com/SomnaiseResearch/terra"

	// HomeDirName is the per-user state directory inside $HOME.
	HomeDirName = ".terrafy"
	// ProjectDirName is the per-project configuration directory.
	ProjectDirName = ".terrafy"
	// ProjectFile is the project memory file read into every session.
	ProjectFile = "TERRAFY.md"
	// EnvPrefix prefixes every environment variable the CLI reads.
	EnvPrefix = "TERRAFY_"
)

// Brand colors. The gradient runs from molten rock to a living world, the
// idea behind terraforming: Magma, Ember, Sun, Lime, Terra, Glacier.
const (
	Magma   = "#FF4D2E"
	Ember   = "#FF8F1F"
	Sun     = "#FFC83D"
	Lime    = "#A3E635"
	Terra   = "#2BD576"
	Glacier = "#2EC5FF"
	Space   = "#0A0E12"
	Basalt  = "#121820"
	Slate   = "#263241"
	Mist    = "#8A97A6"
	Fog     = "#E7ECEF"
)

// Gradient is the brand gradient for dark backgrounds, left to right.
var Gradient = []string{Magma, Ember, Sun, Lime, Terra, Glacier}

// GradientLight is the brand gradient for light backgrounds.
var GradientLight = []string{"#E0391B", "#E8760A", "#D9A20F", "#6FAE12", "#0E9F55", "#0A84B8"}

// Palette is the color system of the interface. Values are hex strings so
// terminal renderers and the SVG generator share them.
type Palette struct {
	Primary   string // Terra green: prompt, titles, progress
	Secondary string // Glacier cyan: links, info
	Accent    string // Sun: highlights
	Hot       string // Magma: brand emphasis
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
	Primary:   Terra,
	Secondary: Glacier,
	Accent:    Sun,
	Hot:       Magma,
	Muted:     Mist,
	Subtle:    Slate,
	Surface:   Basalt,

	Create:  Terra,
	Update:  Sun,
	Replace: "#FF5FD2",
	Destroy: "#FF4D4D",
	Read:    Glacier,

	Critical: "#FF3D6E",
	High:     "#FF6B4A",
	Medium:   Sun,
	Low:      Glacier,
	Info:     Mist,

	Success: Terra,
	Warning: Sun,
	Error:   "#FF4D4D",
}

// Light is the palette for light terminal backgrounds.
var Light = Palette{
	Primary:   "#0E9F55",
	Secondary: "#0A84B8",
	Accent:    "#B7791F",
	Hot:       "#E0391B",
	Muted:     "#5B6770",
	Subtle:    "#C9D2D8",
	Surface:   "#EEF2F0",

	Create:  "#0E9F55",
	Update:  "#B7791F",
	Replace: "#C2189B",
	Destroy: "#D32F2F",
	Read:    "#0A84B8",

	Critical: "#C2185B",
	High:     "#D84315",
	Medium:   "#B7791F",
	Low:      "#0A84B8",
	Info:     "#5B6770",

	Success: "#0E9F55",
	Warning: "#B7791F",
	Error:   "#D32F2F",
}

// Planet is the logo mark: a terraformed planet built from strata. Each
// line is colored top to bottom from Glacier to Magma.
var Planet = [6]string{
	"  ▄▄████▄▄  ",
	" ██████████ ",
	"▀▀▀▀▀▀▀▀▀▀▀▀",
	"████████████",
	" ▄▄▄▄▄▄▄▄▄▄ ",
	"    ▄▄▄▄    ",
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
		return Terra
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
