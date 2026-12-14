// Package brand holds every user-visible name, color and glyph of the product.
//
// The product is called Terra for now. Renaming it means changing the
// constants in this file (and the Go module path), nothing else: all other
// packages read names, directories and environment prefixes from here.
package brand

import "strings"

const (
	// Name is the product name as shown to users.
	Name = "Terra"
	// Binary is the executable name.
	Binary = "terra"
	// Tagline is the one-line description shown under the logo.
	Tagline = "the terraform coding agent"
	// Org is the organization that publishes the project.
	Org = "Somnaise Research"
	// RepoURL is the canonical source repository.
	RepoURL = "https://github.com/SomnaiseResearch/terra"

	// HomeDirName is the per-user state directory inside $HOME.
	HomeDirName = ".terra"
	// ProjectDirName is the per-project configuration directory.
	ProjectDirName = ".terra"
	// ProjectFile is the project memory file read into every session.
	ProjectFile = "TERRA.md"
	// EnvPrefix prefixes every environment variable the CLI reads.
	EnvPrefix = "TERRA_"
)

// Palette is the brand color system. Values are hex strings so they can be
// used by terminal renderers and by the SVG assets alike. Dark and light
// variants keep text readable on both terminal backgrounds.
type Palette struct {
	Primary   string // emerald, the brand color
	Secondary string // cyan, used in gradients and links
	Accent    string // sand, used sparingly for highlights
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
	Primary:   "#34D399",
	Secondary: "#22D3EE",
	Accent:    "#F4C27A",
	Muted:     "#8A9A93",
	Subtle:    "#33403A",
	Surface:   "#16201C",

	Create:  "#4ADE80",
	Update:  "#FBBF24",
	Replace: "#F472B6",
	Destroy: "#F87171",
	Read:    "#60A5FA",

	Critical: "#FF4D6D",
	High:     "#F87171",
	Medium:   "#FBBF24",
	Low:      "#60A5FA",
	Info:     "#8A9A93",

	Success: "#4ADE80",
	Warning: "#FBBF24",
	Error:   "#F87171",
}

// Light is the palette for light terminal backgrounds.
var Light = Palette{
	Primary:   "#047857",
	Secondary: "#0E7490",
	Accent:    "#A16207",
	Muted:     "#5B6B64",
	Subtle:    "#C9D4CF",
	Surface:   "#E8F0EC",

	Create:  "#15803D",
	Update:  "#A16207",
	Replace: "#BE185D",
	Destroy: "#B91C1C",
	Read:    "#1D4ED8",

	Critical: "#BE123C",
	High:     "#B91C1C",
	Medium:   "#A16207",
	Low:      "#1D4ED8",
	Info:     "#5B6B64",

	Success: "#15803D",
	Warning: "#A16207",
	Error:   "#B91C1C",
}

// Gradient is the three-stop logo gradient, from the summit to the valley.
var Gradient = [3]string{"#22D3EE", "#34D399", "#A3E635"}

// Mark is the terraced-hill logo mark. Each line is one stratum and is
// colored with the matching gradient stop.
var Mark = [3]string{
	"    ▂▄▂    ",
	"  ▂▄███▄▂  ",
	"▂▄███████▄▂",
}

// glyphs is a two-line block font. Each entry holds the top and bottom row of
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
