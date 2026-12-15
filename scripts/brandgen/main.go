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

	"github.com/SomnaiseResearch/terrafy/internal/brand"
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
		"mark.svg":       markSVG(512),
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

type pt struct{ x, y float64 }

type poly struct {
	pts   []pt
	color string
}

// iso projects isometric coordinates (x right-back, y left-back, z up).
func iso(x, y, z float64) pt {
	const c = 0.8660254
	return pt{(x - y) * c, (x+y)*0.5 - z}
}

// stack returns the terraced stack in unit space, bottom first, and the
// center of the spark.
func stack(dark bool) ([]poly, pt) {
	slabs := brand.MarkSlabs(dark) // top first
	const base, h, gap = 6.0, 1.15, 0.42
	widths := []float64{6.0, 4.2, 2.4}
	var out []poly
	for i := len(slabs) - 1; i >= 0; i-- {
		level := len(slabs) - 1 - i
		w := widths[level]
		off := (base - w) / 2
		z := float64(level) * (h + gap)
		p := func(x, y, zz float64) pt { return iso(x+off, y+off, zz+z) }
		col := slabs[i].Color
		left := []pt{p(0, w, 0), p(w, w, 0), p(w, w, h), p(0, w, h)}
		right := []pt{p(w, 0, 0), p(w, w, 0), p(w, w, h), p(w, 0, h)}
		top := []pt{p(0, 0, h), p(w, 0, h), p(w, w, h), p(0, w, h)}
		out = append(out, poly{left, col}, poly{right, brand.Shade(col, 0.62)}, poly{top, brand.Tint(col, 0.28)})
	}
	topZ := 2*(h+gap) + h
	center := iso(3, 3, topZ)
	return out, pt{center.x, center.y - 2.2}
}

func star(c pt, r, inner float64) []pt {
	var pts []pt
	for k := 0; k < 8; k++ {
		a := float64(k)*math.Pi/4 - math.Pi/2
		rr := r
		if k%2 == 1 {
			rr = r * inner
		}
		pts = append(pts, pt{c.x + rr*math.Cos(a), c.y + rr*math.Sin(a)})
	}
	return pts
}

// isoMark renders the mark fitted into a square of size s at (x, y).
func isoMark(id string, x, y, s float64, dark bool, glow bool) string {
	polys, sparkC := stack(dark)
	sparkR := 1.25
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	extend := func(p pt) {
		minX, minY = math.Min(minX, p.x), math.Min(minY, p.y)
		maxX, maxY = math.Max(maxX, p.x), math.Max(maxY, p.y)
	}
	for _, p := range polys {
		for _, q := range p.pts {
			extend(q)
		}
	}
	extend(pt{sparkC.x, sparkC.y - sparkR})
	w, h := maxX-minX, maxY-minY
	scale := s / math.Max(w, h)
	ox := x + (s-w*scale)/2 - minX*scale
	oy := y + (s-h*scale)/2 - minY*scale
	tr := func(p pt) string { return fmt.Sprintf("%.2f,%.2f", ox+p.x*scale, oy+p.y*scale) }
	spark := brand.Spark
	if !dark {
		spark = "#0891B2"
	}
	var b strings.Builder
	if glow {
		cx, cy := ox+(minX+w/2)*scale, oy+(minY+h*0.62)*scale
		fmt.Fprintf(&b, `<defs><radialGradient id="%s-g"><stop offset="0" stop-color="%s" stop-opacity="0.45"/><stop offset="1" stop-color="%s" stop-opacity="0"/></radialGradient>`, id, brand.Violet, brand.Violet)
		fmt.Fprintf(&b, `<radialGradient id="%s-s"><stop offset="0" stop-color="%s" stop-opacity="0.7"/><stop offset="1" stop-color="%s" stop-opacity="0"/></radialGradient></defs>`, id, spark, spark)
		fmt.Fprintf(&b, `<circle cx="%.2f" cy="%.2f" r="%.2f" fill="url(#%s-g)"/>`, cx, cy, s*0.62, id)
		sc := pt{ox + sparkC.x*scale, oy + sparkC.y*scale}
		fmt.Fprintf(&b, `<circle cx="%.2f" cy="%.2f" r="%.2f" fill="url(#%s-s)"/>`, sc.x, sc.y, sparkR*scale*1.9, id)
	}
	for _, p := range polys {
		var pts []string
		for _, q := range p.pts {
			pts = append(pts, tr(q))
		}
		fmt.Fprintf(&b, `<polygon fill="%s" points="%s"/>`, p.color, strings.Join(pts, " "))
	}
	var sp []string
	for _, q := range star(sparkC, sparkR, 0.26) {
		sp = append(sp, tr(q))
	}
	fmt.Fprintf(&b, `<polygon fill="%s" points="%s"/>`, spark, strings.Join(sp, " "))
	return b.String()
}

func stops(colors []string) string {
	var b strings.Builder
	for i, c := range colors {
		fmt.Fprintf(&b, `<stop offset="%.3f" stop-color="%s"/>`, float64(i)/float64(len(colors)-1), c)
	}
	return b.String()
}

func markSVG(size float64) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %.0f" width="%.0f" height="%.0f">`, size, size, size, size)
	fmt.Fprintf(&b, `<title>%s</title>`, brand.Name)
	fmt.Fprintf(&b, `<rect width="%.0f" height="%.0f" rx="%.0f" fill="%s"/>`, size, size, size*0.22, brand.Void)
	b.WriteString(isoMark("mark", size*0.17, size*0.15, size*0.66, true, true))
	b.WriteString(`</svg>`)
	return b.String()
}

// wordmark renders the ANSI Shadow banner as vector shapes at (x, y).
func wordmark(id string, x, y, scale float64, dark bool) (string, float64, float64) {
	colors := brand.Gradient
	shade := 0.5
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
		// Merge runs of full blocks so no hairline seams appear when scaled.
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
			if r == '█' {
				continue
			}
			x0 := x + float64(col)*cw
			y0 := y + float64(row)*ch
			for _, seg := range boxSegments(r) {
				lines.WriteString(`<polyline points="`)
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
	h := float64(len(brand.Banner)) * cellH
	markSize := h * 1.25
	gap := 30.0
	id := map[bool]string{true: "dark", false: "light"}[dark]
	wm, w, _ := wordmark("wm-"+id, markSize+gap, (markSize-h)/2, 1, dark)
	total := markSize + gap + w
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %.0f" width="%.0f" height="%.0f">`, total, markSize, total, markSize)
	fmt.Fprintf(&b, `<title>%s</title>`, brand.Name)
	b.WriteString(isoMark("mk-"+id, 0, 0, markSize, dark, false))
	b.WriteString(wm)
	b.WriteString(`</svg>`)
	return b.String()
}

// isoGrid draws faint isometric lines across the canvas.
func isoGrid(W, H float64, color string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<g stroke="%s" stroke-width="1" opacity="0.55">`, color)
	step := 46.0
	slope := math.Tan(math.Pi / 6)
	for x := -H / slope; x < W+H/slope; x += step {
		fmt.Fprintf(&b, `<line x1="%.1f" y1="0" x2="%.1f" y2="%.1f"/>`, x, x+H/slope, H)
		fmt.Fprintf(&b, `<line x1="%.1f" y1="0" x2="%.1f" y2="%.1f"/>`, x, x-H/slope, H)
	}
	b.WriteString(`</g>`)
	return b.String()
}

func bannerSVG() string {
	const W, H = 1280.0, 640.0
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %.0f" width="%.0f" height="%.0f">`, W, H, W, H)
	fmt.Fprintf(&b, `<title>%s, %s</title>`, brand.Name, brand.Tagline)
	fmt.Fprintf(&b, `<defs><radialGradient id="fade" cx="0.28" cy="0.5" r="0.75"><stop offset="0" stop-color="%s" stop-opacity="0"/><stop offset="1" stop-color="%s" stop-opacity="1"/></radialGradient>`, brand.Void, brand.Void)
	fmt.Fprintf(&b, `<radialGradient id="cool" cx="0.9" cy="0.1" r="0.6"><stop offset="0" stop-color="%s" stop-opacity="0.16"/><stop offset="1" stop-color="%s" stop-opacity="0"/></radialGradient></defs>`, brand.Spark, brand.Spark)
	fmt.Fprintf(&b, `<rect width="%.0f" height="%.0f" fill="%s"/>`, W, H, brand.Void)
	b.WriteString(isoGrid(W, H, brand.Dusk))
	fmt.Fprintf(&b, `<rect width="%.0f" height="%.0f" fill="url(#fade)"/><rect width="%.0f" height="%.0f" fill="url(#cool)"/>`, W, H, W, H)
	b.WriteString(isoMark("b", 70, 150, 330, true, true))
	wm, _, _ := wordmark("b-wm", 470, 200, 1.08, true)
	b.WriteString(wm)
	font := `font-family="JetBrains Mono, SF Mono, Menlo, Consolas, monospace"`
	fmt.Fprintf(&b, `<text x="472" y="398" %s font-size="32" fill="%s">%s</text>`, font, brand.Mist, brand.Tagline)
	x := 472.0
	for _, c := range []string{"schema grounded", "plan verified", "security gated", "sandbox apply"} {
		cw := float64(len(c))*11.2 + 34
		fmt.Fprintf(&b, `<rect x="%.1f" y="440" width="%.1f" height="40" rx="20" fill="%s" stroke="%s"/>`, x, cw, brand.Nebula, brand.Dusk)
		fmt.Fprintf(&b, `<circle cx="%.1f" cy="460" r="4" fill="%s"/>`, x+17, brand.Spark)
		fmt.Fprintf(&b, `<text x="%.1f" y="466" %s font-size="17" fill="%s">%s</text>`, x+28, font, brand.Fog, c)
		x += cw + 12
	}
	fmt.Fprintf(&b, `<text x="472" y="560" %s font-size="20" fill="%s" opacity="0.85">AWS · Azure · Google Cloud · Terraform &amp; OpenTofu</text>`, font, brand.Mist)
	fmt.Fprintf(&b, `<text x="472" y="592" %s font-size="16" fill="%s">by %s</text>`, font, brand.Mist, brand.Org)
	b.WriteString(`</svg>`)
	return b.String()
}
