// Package textsafe removes content that is invisible to a human reader but
// visible to a model: HTML comments and zero-width or bidirectional control
// characters. Hidden text is a documented prompt injection vector in
// repository files and web pages.
package textsafe

import "regexp"

var (
	htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	invisible   = regexp.MustCompile(`[\x{200B}-\x{200F}\x{202A}-\x{202E}\x{2060}-\x{2064}\x{2066}-\x{2069}\x{FEFF}\x{E0000}-\x{E007F}]`)
)

// StripHidden removes HTML comments and invisible characters.
func StripHidden(s string) string {
	s = htmlComment.ReplaceAllString(s, "")
	return invisible.ReplaceAllString(s, "")
}

// StripInvisible removes only invisible characters, keeping comments.
func StripInvisible(s string) string {
	return invisible.ReplaceAllString(s, "")
}

// HasHidden reports whether text contains hidden comments or invisible characters.
func HasHidden(s string) bool {
	return htmlComment.MatchString(s) || invisible.MatchString(s)
}

// HasInvisible reports whether text contains invisible characters.
func HasInvisible(s string) bool {
	return invisible.MatchString(s)
}

var revealed = regexp.MustCompile(`⟦U\+([0-9A-F]{4,5})⟧`)

// Reveal makes invisible characters visible as ⟦U+XXXX⟧ markers, and
// decodes runs of Unicode tag characters (used to smuggle ASCII text past
// human reviewers) into ⟦hidden text: "..."⟧. It returns the number of
// characters revealed.
func Reveal(s string) (string, int) {
	if !invisible.MatchString(s) {
		return s, 0
	}
	var b []rune
	var tags []rune
	n := 0
	flush := func() {
		if len(tags) > 0 {
			b = append(b, []rune(`⟦hidden text: "`+string(tags)+`"⟧`)...)
			tags = tags[:0]
		}
	}
	for _, r := range s {
		switch {
		case r >= 0xE0000 && r <= 0xE007F:
			n++
			if r >= 0xE0020 && r <= 0xE007E {
				tags = append(tags, r-0xE0000)
			}
		case invisible.MatchString(string(r)):
			flush()
			n++
			b = append(b, []rune(fmtCode(r))...)
		default:
			flush()
			b = append(b, r)
		}
	}
	flush()
	return string(b), n
}

// Unreveal turns ⟦U+XXXX⟧ markers back into the characters, so text the
// model copies from revealed output still matches the file.
func Unreveal(s string) string {
	return revealed.ReplaceAllStringFunc(s, func(m string) string {
		var r rune
		for _, c := range revealed.FindStringSubmatch(m)[1] {
			r = r*16 + hexVal(c)
		}
		return string(r)
	})
}

func fmtCode(r rune) string {
	const hex = "0123456789ABCDEF"
	digits := []byte{}
	for v := r; v > 0; v /= 16 {
		digits = append([]byte{hex[v%16]}, digits...)
	}
	for len(digits) < 4 {
		digits = append([]byte{'0'}, digits...)
	}
	return "⟦U+" + string(digits) + "⟧"
}

func hexVal(c rune) rune {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	default:
		return c - 'A' + 10
	}
}
