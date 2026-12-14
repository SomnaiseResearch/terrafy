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
