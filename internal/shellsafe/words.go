package shellsafe

import (
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// word is one argument as the shell passes it: its value after quote
// removal, and whether that value is fixed before the command runs.
type word struct {
	val   string
	known bool
}

// wordsOf converts the words of a call. A word is not known when the shell
// expands a parameter, a command substitution, a glob or a brace list in
// it, or decodes $'...' escapes: `\terraform`, `te\rraform` and
// `t'erraform'` are terraform, `$'\x74erraform'` and `{terraform,apply}`
// could be anything.
func wordsOf(ws []*syntax.Word) []word {
	out := make([]word, 0, len(ws))
	for _, w := range ws {
		var b strings.Builder
		known := true
		for _, p := range w.Parts {
			switch pp := p.(type) {
			case *syntax.Lit:
				if expands(pp.Value) {
					known = false
				}
				b.WriteString(unescapeUnquoted(pp.Value))
			case *syntax.SglQuoted:
				if pp.Dollar && strings.Contains(pp.Value, `\`) {
					known = false
				}
				b.WriteString(pp.Value)
			case *syntax.DblQuoted:
				if pp.Dollar {
					known = false
				}
				for _, q := range pp.Parts {
					if l, ok := q.(*syntax.Lit); ok {
						b.WriteString(unescapeDouble(l.Value))
					} else {
						known = false
					}
				}
			default:
				known = false
			}
		}
		v := b.String()
		if v == "" && !known {
			v = "$?"
		}
		out = append(out, word{v, known})
	}
	return out
}

// expands reports whether an unquoted literal holds a glob (*, ?, a
// bracket pair) or a brace list ({a,b} or {1..3}) the shell expands.
func expands(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '*', '?':
			return true
		case '[':
			if strings.Contains(s[i+1:], "]") {
				return true
			}
		case '{':
			if j := strings.IndexByte(s[i+1:], '}'); j >= 0 {
				inner := s[i+1 : i+1+j]
				if strings.Contains(inner, ",") || strings.Contains(inner, "..") {
					return true
				}
			}
		}
	}
	return false
}

// unescapeUnquoted removes the backslashes of an unquoted literal; a
// backslash before a newline continues the line.
func unescapeUnquoted(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			if s[i] == '\n' {
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// unescapeDouble removes the backslashes that escape inside double quotes:
// before $, `, ", \ and a newline.
func unescapeDouble(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("$`\"\\\n", s[i+1]) >= 0 {
			i++
			if s[i] == '\n' {
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// wrapperValues lists, per wrapper program, the options that take the next
// word as their value.
var wrapperValues = map[string]map[string]bool{
	"env":        {"-u": true, "--unset": true, "-C": true, "--chdir": true, "-S": true, "--split-string": true, "-P": true},
	"timeout":    {"-s": true, "--signal": true, "-k": true, "--kill-after": true},
	"gtimeout":   {"-s": true, "--signal": true, "-k": true, "--kill-after": true},
	"nice":       {"-n": true, "--adjustment": true},
	"exec":       {"-a": true},
	"time":       {"-f": true, "--format": true, "-o": true, "--output": true},
	"stdbuf":     {"-i": true, "-o": true, "-e": true},
	"caffeinate": {"-t": true, "-w": true},
	"ionice":     {"-c": true, "-n": true, "-p": true},
	"nohup":      {},
	"command":    {},
	"builtin":    {},
	"chronic":    {},
	"unbuffer":   {},
}

// stripWrappers removes programs that only run the rest of the line
// (env, timeout, nice, ...) with their options, and returns the strings
// env -S would split and run.
func stripWrappers(ws []word) (rest []word, code []word) {
	for len(ws) > 0 {
		name := filepath.Base(ws[0].val)
		values, ok := wrapperValues[name]
		if !ok || !ws[0].known {
			return ws, code
		}
		if name == "command" && len(ws) > 1 && (ws[1].val == "-v" || ws[1].val == "-V") {
			return ws[:0], code // a lookup, it runs nothing
		}
		ws = ws[1:]
		for len(ws) > 0 && strings.HasPrefix(ws[0].val, "-") && ws[0].val != "-" {
			opt := ws[0].val
			if opt == "--" {
				ws = ws[1:]
				break
			}
			key, val, hasVal := strings.Cut(opt, "=")
			switch {
			case name == "env" && (key == "-S" || key == "--split-string"):
				if hasVal {
					code = append(code, word{val, ws[0].known})
				} else if len(ws) > 1 {
					code = append(code, ws[1])
					ws = ws[1:]
				}
			case name == "env" && strings.HasPrefix(opt, "-S") && len(opt) > 2:
				code = append(code, word{opt[2:], ws[0].known})
			case values[key] && !hasVal && len(ws) > 1:
				ws = ws[1:]
			}
			ws = ws[1:]
		}
		switch name {
		case "env":
			for len(ws) > 0 && strings.Contains(ws[0].val, "=") && !strings.HasPrefix(ws[0].val, "=") {
				ws = ws[1:]
			}
		case "timeout", "gtimeout":
			if len(ws) > 0 && isDuration(ws[0].val) {
				ws = ws[1:]
			}
		}
	}
	return ws, code
}

// wrappers run the program in their arguments; their own options can hide
// it, so every program named in their arguments is judged.
var wrappers = map[string]bool{
	"sudo": true, "doas": true, "su": true, "nohup": true, "nice": true, "timeout": true, "gtimeout": true,
	"time": true, "env": true, "command": true, "builtin": true, "exec": true, "stdbuf": true,
	"caffeinate": true, "chronic": true, "unbuffer": true, "ionice": true, "taskset": true, "flock": true,
	"xargs": true, "parallel": true, "direnv": true, "aws-vault": true, "op": true, "doppler": true,
	"terramate": true, "dotenv": true, "npx": true, "uvx": true, "mise": true, "asdf": true, "rtx": true,
	"devbox": true, "firejail": true, "strace": true, "ltrace": true, "entr": true, "chamber": true,
	"granted": true, "assume": true, "saml2aws": true, "infisical": true, "dotenvx": true, "with-contenv": true,
}

// shells run a -c string.
var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "mksh": true, "fish": true,
	"busybox": true, "ash": true,
}

// shellCode returns the -c string of a shell call (bash -lc 'x', sh -e -c
// "x"), or false when the shell runs a script file or reads stdin.
func shellCode(args []word) (word, bool) {
	cflag := false
	for i := 1; i < len(args); i++ {
		v := args[i].val
		switch {
		case (v == "-o" || v == "+o") && i+1 < len(args):
			i++
		case strings.HasPrefix(v, "--"):
		case strings.HasPrefix(v, "-") || strings.HasPrefix(v, "+"):
			if strings.Contains(v, "c") {
				cflag = true
			}
		default:
			if cflag {
				return args[i], true
			}
			return word{}, false
		}
	}
	return word{}, false
}

// sshValues are ssh options that take a value.
var sshValues = map[string]bool{
	"-b": true, "-c": true, "-D": true, "-E": true, "-e": true, "-F": true, "-I": true, "-i": true, "-J": true,
	"-L": true, "-l": true, "-m": true, "-O": true, "-o": true, "-p": true, "-Q": true, "-R": true, "-S": true,
	"-W": true, "-w": true, "-B": true, "-P": true,
}

// remoteCode returns the command an ssh call runs on the remote host.
func remoteCode(args []word) (word, bool) {
	i := 1
	for i < len(args) && strings.HasPrefix(args[i].val, "-") {
		if sshValues[args[i].val] {
			i++
		}
		i++
	}
	i++ // the host
	if i >= len(args) {
		return word{}, false
	}
	return joinWords(args[i:]), true
}

func joinWords(ws []word) word {
	vals := make([]string, len(ws))
	known := true
	for i, w := range ws {
		vals[i] = w.val
		known = known && w.known
	}
	return word{strings.Join(vals, " "), known}
}
