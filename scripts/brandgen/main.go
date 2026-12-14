// Command brandgen writes the SVG brand assets from internal/brand, so the
// terminal logo and the images always share colors and shapes.
//
//	go run ./scripts/brandgen -out assets
package main

import (
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/brand"
)

const (
	cellW = 12.0
	cellH = 24.0
)

func main() {
	out := flag.String("out", "assets", "output directory")
	flag.Parse()
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fail(err)
	}
	files := map[string]string{
		"mark.svg":       markSVG(512, true),
		"logo-dark.svg":  logoSVG(true),
		"logo-light.svg": logoSVG(false),
		"banner.svg":     bannerSVG(),
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(*out, name), []byte(content), 0o644); err != nil {
			fail(err)
		}
		fmt.Println("wrote", filepath.Join(*out, name))
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func stops(colors []string) string {
	var b strings.Builder
	for i, c := range colors {
		fmt.Fprintf(&b, `<stop offset="%.3f" stop-color="%s"/>`, float64(i)/float64(len(colors)-1), c)
	}
	return b.String()
}

func reversed(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[len(in)-1-i] = s
	}
	return out
}

// planet draws the striped planet centered at (cx, cy) with radius r.
// Gaps grow toward the bottom like strata thinning out.
func planet(id string, cx, cy, r float64, dark bool) string {
	colors := brand.Gradient
	if !dark {
		colors = brand.GradientLight
	}
	var b strings.Builder
	top := cy - r
	d := 2 * r
	fmt.Fprintf(&b, `<defs><linearGradient id="%s-fill" x1="0" y1="0" x2="0" y2="1">%s</linearGradient>`, id, stops(reversed(colors)))
	fmt.Fprintf(&b, `<clipPath id="%s-clip"><circle cx="%.2f" cy="%.2f" r="%.2f"/></clipPath>`, id, cx, cy, r)
	fmt.Fprintf(&b, `<mask id="%s-bands" maskUnits="userSpaceOnUse" x="%.2f" y="%.2f" width="%.2f" height="%.2f">`, id, cx-r, top, d, d)
	fmt.Fprintf(&b, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="#fff"/>`, cx-r, top, d, d)
	for _, g := range [][2]float64{{0.445, 0.034}, {0.595, 0.05}, {0.73, 0.066}, {0.852, 0.082}} {
		fmt.Fprintf(&b, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="#000"/>`, cx-r, top+g[0]*d, d, g[1]*d)
	}
	b.WriteString(`</mask></defs>`)
	fmt.Fprintf(&b, `<g clip-path="url(#%s-clip)" mask="url(#%s-bands)"><rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="url(#%s-fill)"/></g>`,
		id, id, cx-r, top, d, d, id)
	return b.String()
}

func glow(id string, cx, cy, r float64, color string, opacity float64) string {
	return fmt.Sprintf(`<defs><radialGradient id="%s"><stop offset="0" stop-color="%s" stop-opacity="%.2f"/><stop offset="1" stop-color="%s" stop-opacity="0"/></radialGradient></defs><circle cx="%.2f" cy="%.2f" r="%.2f" fill="url(#%s)"/>`,
		id, color, opacity, color, cx, cy, r, id)
}

func markSVG(size float64, background bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %.0f" width="%.0f" height="%.0f">`, size, size, size, size)
	fmt.Fprintf(&b, `<title>%s</title>`, brand.Name)
	c := size / 2
	if background {
		fmt.Fprintf(&b, `<rect width="%.0f" height="%.0f" rx="%.0f" fill="%s"/>`, size, size, size*0.22, brand.Space)
		b.WriteString(glow("mark-glow-hot", c, c+size*0.12, size*0.46, brand.Magma, 0.30))
		b.WriteString(glow("mark-glow-cool", c, c-size*0.14, size*0.42, brand.Glacier, 0.22))
	}
	b.WriteString(planet("mark", c, c, size*0.33, true))
	b.WriteString(`</svg>`)
	return b.String()
}

// wordmark renders the ANSI Shadow banner as vector shapes at (x, y).
func wordmark(id string, x, y, scale float64, dark bool) (string, float64, float64) {
	colors := brand.Gradient
	shade := 0.45
	if !dark {
		colors = brand.GradientLight
		shade = 0.72
	}
	cols := len([]rune(brand.Banner[0]))
	w := float64(cols) * cellW * scale
	h := float64(len(brand.Banner)) * cellH * scale
	shadow := make([]string, len(colors))
	for i, c := range colors {
		shadow[i] = brand.Shade(c, shade)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<defs><linearGradient id="%s-fill" gradientUnits="userSpaceOnUse" x1="%.2f" y1="0" x2="%.2f" y2="0">%s</linearGradient>`, id, x, x+w, stops(colors))
	fmt.Fprintf(&b, `<linearGradient id="%s-shadow" gradientUnits="userSpaceOnUse" x1="%.2f" y1="0" x2="%.2f" y2="0">%s</linearGradient></defs>`, id, x, x+w, stops(shadow))
	cw, ch := cellW*scale, cellH*scale
	sw := cw * 0.1
	var blocks, lines strings.Builder
	for row, line := range brand.Banner {
		runes := []rune(line)
		// Merge horizontal runs of full blocks into one rectangle each and
		// overlap rows slightly, so no hairline seams appear when scaled.
		for col := 0; col < len(runes); {
			if runes[col] != '█' {
				col++
				continue
			}
			end := col
			for end < len(runes) && runes[end] == '█' {
				end++
			}
			fmt.Fprintf(&blocks, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f"/>`,
				x+float64(col)*cw, y+float64(row)*ch-0.5, float64(end-col)*cw, ch+1)
			col = end
		}
		for col, r := range runes {
			x0 := x + float64(col)*cw
			y0 := y + float64(row)*ch
			if r == '█' {
				continue
			}
			for _, seg := range boxSegments(r) {
				fmt.Fprintf(&lines, `<polyline points="`)
				for i, p := range seg {
					if i > 0 {
						lines.WriteByte(' ')
					}
					fmt.Fprintf(&lines, "%.2f,%.2f", x0+p[0]*cw, y0+p[1]*ch)
				}
				lines.WriteString(`"/>`)
			}
		}
	}
	fmt.Fprintf(&b, `<g fill="none" stroke="url(#%s-shadow)" stroke-width="%.2f" stroke-linecap="square">%s</g>`, id, sw, lines.String())
	fmt.Fprintf(&b, `<g fill="url(#%s-fill)">%s</g>`, id, blocks.String())
	return b.String(), w, h
}

// boxSegments returns the double-line strokes of a box drawing character
// in cell coordinates (0..1).
func boxSegments(r rune) [][][2]float64 {
	const a, c = 0.32, 0.68
	switch r {
	case '═':
		return [][][2]float64{{{0, a}, {1, a}}, {{0, c}, {1, c}}}
	case '║':
		return [][][2]float64{{{a, 0}, {a, 1}}, {{c, 0}, {c, 1}}}
	case '╗':
		return [][][2]float64{{{0, a}, {c, a}, {c, 1}}, {{0, c}, {a, c}, {a, 1}}}
	case '╔':
		return [][][2]float64{{{1, a}, {a, a}, {a, 1}}, {{1, c}, {c, c}, {c, 1}}}
	case '╚':
		return [][][2]float64{{{a, 0}, {a, c}, {1, c}}, {{c, 0}, {c, a}, {1, a}}}
	case '╝':
		return [][][2]float64{{{c, 0}, {c, c}, {0, c}}, {{a, 0}, {a, a}, {0, a}}}
	}
	return nil
}

func logoSVG(dark bool) string {
	scale := 1.0
	markSize := float64(len(brand.Banner)) * cellH * scale
	gap := 34.0
	wm, w, h := wordmark(map[bool]string{true: "wm-dark", false: "wm-light"}[dark], markSize+gap, 0, scale, dark)
	total := markSize + gap + w
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="-4 -4 %.0f %.0f" width="%.0f" height="%.0f">`, total+8, h+8, total+8, h+8)
	fmt.Fprintf(&b, `<title>%s</title>`, brand.Name)
	b.WriteString(planet(map[bool]string{true: "pl-dark", false: "pl-light"}[dark], markSize/2, h/2, markSize*0.47, dark))
	b.WriteString(wm)
	b.WriteString(`</svg>`)
	return b.String()
}

// contours draws soft topographic lines around a center.
func contours(cx, cy float64, n int, color string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<g fill="none" stroke="%s" stroke-width="1.4">`, color)
	for i := 1; i <= n; i++ {
		base := 70.0 * float64(i)
		var pts []string
		for k := 0; k <= 180; k++ {
			t := float64(k) / 180 * 2 * math.Pi
			rr := base * (1 + 0.07*math.Sin(3*t+float64(i)*0.7) + 0.05*math.Cos(5*t-float64(i)*0.3))
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", cx+rr*math.Cos(t)*1.25, cy+rr*math.Sin(t)))
		}
		opacity := 0.55 - float64(i)*0.035
		fmt.Fprintf(&b, `<polyline opacity="%.2f" points="%s"/>`, math.Max(opacity, 0.12), strings.Join(pts, " "))
	}
	b.WriteString(`</g>`)
	return b.String()
}

func bannerSVG() string {
	const W, H = 1280.0, 640.0
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %.0f" width="%.0f" height="%.0f">`, W, H, W, H)
	fmt.Fprintf(&b, `<title>%s, %s</title>`, brand.Name, brand.Tagline)
	fmt.Fprintf(&b, `<rect width="%.0f" height="%.0f" fill="%s"/>`, W, H, brand.Space)
	b.WriteString(contours(1180, 520, 12, brand.Slate))
	b.WriteString(glow("b-hot", 250, 420, 330, brand.Magma, 0.22))
	b.WriteString(glow("b-cool", 1150, 80, 420, brand.Glacier, 0.12))
	b.WriteString(planet("b-planet", 250, 300, 150, true))
	wm, w, _ := wordmark("b-wm", 470, 190, 1.08, true)
	b.WriteString(wm)
	font := `font-family="JetBrains Mono, SF Mono, Menlo, Consolas, monospace"`
	fmt.Fprintf(&b, `<text x="472" y="388" %s font-size="32" fill="%s">%s</text>`, font, brand.Mist, brand.Tagline)
	chips := []string{"schema grounded", "plan verified", "security gated", "sandbox apply"}
	x := 472.0
	for _, c := range chips {
		cw := float64(len(c))*11.2 + 34
		fmt.Fprintf(&b, `<rect x="%.1f" y="430" width="%.1f" height="40" rx="20" fill="%s" stroke="%s"/>`, x, cw, brand.Basalt, brand.Slate)
		fmt.Fprintf(&b, `<circle cx="%.1f" cy="450" r="4" fill="%s"/>`, x+17, brand.Terra)
		fmt.Fprintf(&b, `<text x="%.1f" y="456" %s font-size="17" fill="%s">%s</text>`, x+28, font, brand.Fog, c)
		x += cw + 12
	}
	_ = w
	fmt.Fprintf(&b, `<text x="472" y="560" %s font-size="20" fill="%s" opacity="0.8">AWS · Azure · Google Cloud · Terraform &amp; OpenTofu</text>`, font, brand.Mist)
	fmt.Fprintf(&b, `<text x="472" y="592" %s font-size="16" fill="%s">by %s</text>`, font, brand.Slate, brand.Org)
	b.WriteString(`</svg>`)
	return b.String()
}
