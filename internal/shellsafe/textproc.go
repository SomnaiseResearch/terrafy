package shellsafe

import (
	"regexp"
	"strings"
)

// sedSafe reports whether a sed call only prints, deletes and substitutes
// text. GNU sed runs commands with e and the s///e flag, and GNU and BSD
// sed read and write files with r, R, w, W and s///w. Scripts from files,
// words the shell computes and anything the parser does not know count as
// unsafe.
func sedSafe(c *Command) bool {
	var scripts []string
	var operands []string
	explicit := false
	args := c.Args
	for i := 1; i < len(args); i++ {
		a := args[i]
		if !c.isKnown(i) {
			return false
		}
		switch {
		case a == "--":
			operands = append(operands, args[i+1:]...)
			i = len(args)
		case a == "--expression":
			if i+1 >= len(args) || !c.isKnown(i+1) {
				return false
			}
			i++
			scripts, explicit = append(scripts, args[i]), true
		case strings.HasPrefix(a, "--expression="):
			scripts, explicit = append(scripts, strings.TrimPrefix(a, "--expression=")), true
		case strings.HasPrefix(a, "--"):
			if !sedLongFlags[a] {
				return false
			}
		case strings.HasPrefix(a, "-") && len(a) > 1:
			for k := 1; k < len(a); k++ {
				switch a[k] {
				case 'n', 'E', 'r', 's', 'u', 'z':
				case 'e':
					if k+1 < len(a) {
						scripts = append(scripts, a[k+1:])
					} else {
						if i+1 >= len(args) || !c.isKnown(i+1) {
							return false
						}
						i++
						scripts = append(scripts, args[i])
					}
					explicit, k = true, len(a)
				case 'l':
					if k+1 == len(a) {
						i++
					}
					k = len(a)
				default: // -f reads a script file, -i edits in place
					return false
				}
			}
		default:
			operands = append(operands, a)
		}
	}
	if !explicit {
		if len(operands) == 0 {
			return false
		}
		scripts = append(scripts, operands[0])
	}
	for _, s := range scripts {
		if !sedScriptSafe(s) {
			return false
		}
	}
	return true
}

var sedLongFlags = map[string]bool{
	"--quiet": true, "--silent": true, "--regexp-extended": true, "--posix": true, "--sandbox": true,
	"--debug": true, "--null-data": true, "--zero-terminated": true, "--separate": true, "--unbuffered": true,
}

// sedScriptSafe parses a sed script and accepts only commands that print,
// delete or move text between the buffers, and substitutions without the
// e and w flags.
func sedScriptSafe(s string) bool {
	i, n := 0, len(s)
	blanks := func() {
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
	}
	for {
		for i < n && strings.IndexByte(" \t\n;}", s[i]) >= 0 {
			i++
		}
		if i >= n {
			return true
		}
		if s[i] == '#' {
			for i < n && s[i] != '\n' {
				i++
			}
			continue
		}
		if !sedAddress(s, &i, false) {
			return false
		}
		blanks()
		if i < n && s[i] == ',' {
			i++
			blanks()
			if i < n && (s[i] == '+' || s[i] == '~') {
				i++
				for i < n && isDigit(s[i]) {
					i++
				}
			} else if !sedAddress(s, &i, true) {
				return false
			}
			blanks()
		}
		if i < n && s[i] == '!' {
			i++
			blanks()
		}
		if i >= n {
			return false
		}
		cmd := s[i]
		i++
		switch cmd {
		case '{':
			continue
		case 'p', 'P', 'd', 'D', 'n', 'N', 'g', 'G', 'h', 'H', 'x', '=', 'z', 'F':
		case 'l', 'q', 'Q':
			blanks()
			for i < n && isDigit(s[i]) {
				i++
			}
		case 's':
			if !sedDelimited(s, &i, 2) {
				return false
			}
			for i < n && strings.IndexByte("gpiImM0123456789", s[i]) >= 0 {
				i++
			}
		case 'y':
			if !sedDelimited(s, &i, 2) {
				return false
			}
		default: // a, i, c, e, r, R, w, W, labels, branches and unknown commands
			return false
		}
		blanks()
		if i < n && strings.IndexByte(";\n}#", s[i]) < 0 {
			return false
		}
	}
}

// sedAddress parses an optional address (3, $, 2~4, /re/I, \cREc); with
// required set, a missing address is an error.
func sedAddress(s string, i *int, required bool) bool {
	n := len(s)
	if *i >= n {
		return !required
	}
	switch c := s[*i]; {
	case isDigit(c):
		for *i < n && isDigit(s[*i]) {
			*i++
		}
		if *i < n && s[*i] == '~' {
			*i++
			for *i < n && isDigit(s[*i]) {
				*i++
			}
		}
	case c == '$':
		*i++
	case c == '/':
		if !sedDelimited(s, i, 1) {
			return false
		}
		for *i < n && (s[*i] == 'I' || s[*i] == 'M') {
			*i++
		}
	case c == '\\':
		*i++
		if !sedDelimited(s, i, 1) {
			return false
		}
		for *i < n && (s[*i] == 'I' || s[*i] == 'M') {
			*i++
		}
	default:
		return !required
	}
	return true
}

// sedDelimited skips parts delimited by the character at s[*i]. The first
// part is a regular expression: a delimiter inside a bracket expression
// ends it for GNU sed but not for BSD sed, so that case counts as unsafe,
// as does a newline, which sed rejects.
func sedDelimited(s string, i *int, parts int) bool {
	n := len(s)
	if *i >= n || s[*i] == '\\' || s[*i] == '\n' {
		return false
	}
	d := s[*i]
	*i++
	for p := 0; p < parts; p++ {
		for {
			if *i >= n || s[*i] == '\n' {
				return false
			}
			c := s[*i]
			switch {
			case c == '\\':
				*i += 2
				continue
			case c == d:
				*i++
			case c == '[' && p == 0:
				end := bracketEnd(s, *i)
				if end < 0 || strings.IndexByte(s[*i:end], d) >= 0 {
					return false
				}
				*i = end + 1
				continue
			default:
				*i++
				continue
			}
			break
		}
	}
	return true
}

// bracketEnd returns the index of the ] that closes the bracket expression
// starting at s[i], or -1.
func bracketEnd(s string, i int) int {
	j := i + 1
	if j < len(s) && s[j] == '^' {
		j++
	}
	if j < len(s) && s[j] == ']' {
		j++
	}
	for j < len(s) {
		switch {
		case s[j] == '[' && j+1 < len(s) && strings.IndexByte(":.=", s[j+1]) >= 0:
			end := strings.Index(s[j+2:], string(s[j+1])+"]")
			if end < 0 {
				return -1
			}
			j += end + 4
		case s[j] == ']':
			return j
		case s[j] == '\n':
			return -1
		default:
			j++
		}
	}
	return -1
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// awkUnsafeRE finds awk code that runs commands, loads extensions or reads
// the environment.
var awkUnsafeRE = regexp.MustCompile(`system|getline|ENVIRON|PROCINFO|@load|@include|\|&`)

// awkRedirectRE finds print and printf with an output redirection.
var awkRedirectRE = regexp.MustCompile(`\bprintf?\b[^;}\n]*>`)

// awkSafe reports whether an awk call only reads its input: the program is
// on the command line, fixed before it runs, and has no system, getline,
// pipe, output redirection, environment access or extension.
func awkSafe(c *Command) bool {
	prog, ok := awkProgram(c)
	if !ok || awkUnsafeRE.MatchString(prog) || awkRedirectRE.MatchString(prog) {
		return false
	}
	for j := 0; j < len(prog); j++ {
		if prog[j] == '|' {
			if j+1 < len(prog) && prog[j+1] == '|' {
				j++
				continue
			}
			return false
		}
	}
	return true
}

// awkProgram returns the program text of an awk call; false when it comes
// from a file (-f) or an option this parser does not know.
func awkProgram(c *Command) (string, bool) {
	args := c.Args
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			if i+1 < len(args) && c.isKnown(i+1) {
				return args[i+1], true
			}
			return "", false
		case a == "-F" || a == "-v":
			i++
		case strings.HasPrefix(a, "-F") || strings.HasPrefix(a, "-v"):
		case strings.HasPrefix(a, "-") && a != "-":
			return "", false
		default:
			return a, c.isKnown(i)
		}
	}
	return "", false
}

// jqEnvRE finds jq filters that read the environment.
var jqEnvRE = regexp.MustCompile(`\benv\b|\$ENV\b`)

// secretVarRE matches names of environment variables that hold secrets or
// point to key files.
var secretVarRE = regexp.MustCompile(`(?i)secret|token|passw(or)?d|api_?key|access_?key|private_?key|credential|session_key|connection_string|signing_key|authorization|(^|_)auth($|_)|(^|_)pat($|_)`)

// printsEnvironment reports whether a command prints environment variables
// wholesale: printenv, a bare set, and jq filters that read env. A bare
// env and export or declare without names are found by the caller.
func printsEnvironment(c *Command) bool {
	name := c.Args[0]
	switch name {
	case "printenv":
		return true
	case "set":
		return len(c.Args) == 1
	case "jq", "gojq", "jaq":
		for _, a := range c.Args[1:] {
			if jqEnvRE.MatchString(a) {
				return true
			}
		}
	}
	return false
}
