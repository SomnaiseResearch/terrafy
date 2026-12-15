package tools

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/shellsafe"
)

// commandRefs is what a shell command reaches on disk, as far as its text
// shows: a static check that catches the usual and accidental ways, not a
// sandbox (a script can always build a path at run time).
type commandRefs struct {
	// files are the existing files and directories the command names, by
	// their path as written and, for symlinks, by their target.
	files []string
	// outside are those outside the project root and Terrafy's own work
	// directories.
	outside []string
}

// refWordRE splits command text into words that may name files: quotes,
// separators, redirections and = end a word.
var refWordRE = regexp.MustCompile("[^\\s'\"`;|&<>()=]+")

// topLevelDirs appear as text far more often than as file accesses
// (tr '/' '_', grep '/etc' main.tf): they count only where a command
// takes them as files to read or list (grep -r AKIA /home, find /), see
// dirOperands.
var topLevelDirs = map[string]bool{
	"/": true, "/etc": true, "/tmp": true, "/var": true, "/usr": true, "/opt": true, "/bin": true, "/sbin": true,
	"/dev": true, "/private": true, "/Users": true, "/home": true, "/Library": true, "/System": true,
	"/Applications": true, "/Volumes": true, "/root": true, "/proc": true, "/sys": true, "/srv": true, "/mnt": true,
}

// analyzeRefs finds the files a command names: in its arguments (quotes
// removed), anywhere in its text (script code such as open('x.tfstate')),
// after $HOME and $PWD expansion, globs and brace lists, relative to the
// working directory, the project root and every directory it changes to.
func analyzeRefs(env *Env, command string, an shellsafe.Analysis) commandRefs {
	var refs commandRefs
	if env == nil || env.WorkDir == "" {
		return refs
	}
	home, _ := os.UserHomeDir()
	text := expandVars(command, home, env.WorkDir)

	// Arguments of echo and printf are printed, not read (echo "*.tfstate"
	// >> .gitignore): their words do not count, unless the same word also
	// appears elsewhere in the command.
	inert := map[string]int{}
	for _, c := range an.Commands {
		if len(c.Args) > 1 && (c.Args[0] == "echo" || c.Args[0] == "printf") {
			for _, arg := range c.Args[1:] {
				for _, w := range refWordRE.FindAllString(expandVars(arg, home, env.WorkDir), -1) {
					inert[w]++
				}
			}
		}
	}
	counts := map[string]int{}
	for _, w := range refWordRE.FindAllString(text, -1) {
		counts[w]++
	}
	words := map[string]bool{}
	for w, n := range counts {
		if n > inert[w] {
			words[w] = true
		}
	}
	bases := []string{env.WorkDir}
	if env.Root != "" && env.Root != env.WorkDir {
		bases = append(bases, env.Root)
	}
	for _, c := range an.Commands {
		if len(c.Args) > 0 && (c.Args[0] == "echo" || c.Args[0] == "printf") {
			continue
		}
		for i, arg := range c.Args {
			if i == 0 {
				continue // the program
			}
			words[expandVars(arg, home, env.WorkDir)] = true
		}
		// Directories the command changes to resolve later relative names.
		if len(c.Args) > 1 && (c.Args[0] == "cd" || c.Args[0] == "pushd") {
			if d := resolveWord(c.Args[1], env.WorkDir, home); d != "" {
				if st, err := os.Stat(d); err == nil && st.IsDir() {
					bases = append(bases, d)
				}
			}
		}
	}

	seen := map[string]bool{}
	addFile := func(p string) {
		p = filepath.Clean(p)
		if seen[p] {
			return
		}
		seen[p] = true
		refs.files = append(refs.files, p)
		real, err := filepath.EvalSymlinks(p)
		if err == nil && real != p && !seen[real] {
			seen[real] = true
			refs.files = append(refs.files, real)
		}
	}
	for w := range words {
		for _, v := range wordVariants(w) {
			for _, b := range expandBraces(v) {
				for _, cand := range candidates(b, bases, home) {
					if k := strings.IndexAny(cand, "*?["); k >= 0 {
						matches, _ := filepath.Glob(cand)
						if len(matches) > 500 {
							matches = matches[:500]
						}
						for _, m := range matches {
							addFile(m)
						}
						// The directory a glob lists counts too (ls /other/*.json
						// reaches /other even when nothing matches).
						if dir := filepath.Dir(cand[:k] + "x"); dir != "" {
							if st, err := os.Stat(dir); err == nil && st.IsDir() {
								addFile(dir)
							}
						}
						continue
					}
					if _, err := os.Lstat(cand); err == nil {
						addFile(cand)
					}
				}
			}
		}
	}

	reads := dirOperands(an)
	for _, p := range refs.files {
		if harmlessPaths[p] || (topLevelDirs[p] && !reads[p]) || withinReal(env, p) {
			continue
		}
		refs.outside = append(refs.outside, p)
	}
	return refs
}

// textOnly are commands that take a top-level directory as text or only
// look at its name, never reading or listing it.
var textOnly = map[string]bool{
	"tr": true, "sed": true, "awk": true, "gawk": true, "cut": true, "echo": true, "printf": true,
	"basename": true, "dirname": true, "realpath": true, "test": true, "[": true, "[[": true, "expr": true, "mktemp": true,
}

// grepLike commands take a pattern as their first operand unless -e or -f
// gives it.
var grepLike = map[string]bool{"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true, "ack": true}

// dirOperands returns the top-level directories that commands take as
// files to read or list. Unknown commands count as reading; a misread
// option value only makes a word count, so errors lead to a question.
func dirOperands(an shellsafe.Analysis) map[string]bool {
	out := map[string]bool{}
	for _, c := range an.Commands {
		if len(c.Args) == 0 || textOnly[filepath.Base(c.Args[0])] {
			continue
		}
		pattern := grepLike[filepath.Base(c.Args[0])]
		for _, a := range c.Args[1:] {
			if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsAny(a[1:], "ef") ||
				strings.HasPrefix(a, "--regexp") || strings.HasPrefix(a, "--file") {
				pattern = false // the pattern comes from an option
			}
		}
		for _, a := range c.Args[1:] {
			if strings.HasPrefix(a, "-") {
				continue
			}
			if pattern {
				pattern = false
				continue
			}
			if p := filepath.Clean(a); topLevelDirs[p] {
				out[p] = true
			}
		}
	}
	return out
}

// expandVars replaces $HOME, ${HOME}, $PWD and ${PWD}, the variables
// commands use to reach files, with their values.
func expandVars(s, home, pwd string) string {
	if !strings.Contains(s, "$") {
		return s
	}
	r := []string{"${PWD}", pwd, "$PWD", pwd}
	if home != "" {
		r = append(r, "${HOME}", home, "$HOME", home)
	}
	return strings.NewReplacer(r...).Replace(s)
}

// wordVariants returns the path forms a word may carry: as written, without
// a leading @ (curl -d @file) or file:// scheme, and the path glued to a
// short flag (-f/etc/passwd).
func wordVariants(w string) []string {
	if strings.Contains(w, "\\") {
		w = unescape(w) // my\ key.pem is "my key.pem"
	}
	out := []string{w}
	if strings.HasPrefix(w, "@") {
		out = append(out, w[1:])
	}
	if strings.HasPrefix(w, "file://") {
		out = append(out, strings.TrimPrefix(w, "file://"))
	}
	if strings.HasPrefix(w, "-") {
		if i := strings.IndexAny(w, "/~"); i > 1 {
			out = append(out, w[i:])
		}
	}
	return out
}

// candidates turns a word into absolute paths to check: itself when it is
// absolute or starts with ~, else relative to each base directory. URLs and
// plain dots are skipped.
func candidates(w string, bases []string, home string) []string {
	if w == "" || w == "." || w == ".." || strings.Contains(w, "://") || len(w) > 1024 {
		return nil
	}
	if p := resolveWord(w, "", home); p != "" {
		return []string{p}
	}
	out := make([]string, 0, len(bases))
	for _, b := range bases {
		out = append(out, filepath.Join(b, w))
	}
	return out
}

// resolveWord makes an absolute or ~ path absolute; relative paths are
// joined to dir, or return "" when dir is empty.
func resolveWord(w, dir, home string) string {
	switch {
	case w == "~" || strings.HasPrefix(w, "~/"):
		if home == "" {
			return ""
		}
		return filepath.Join(home, strings.TrimPrefix(w, "~"))
	case filepath.IsAbs(w):
		return filepath.Clean(w)
	case dir != "":
		return filepath.Join(dir, w)
	}
	return ""
}

// braceRE finds the first {a,b} list of a word.
var braceRE = regexp.MustCompile(`\{([^{}]*,[^{}]*)\}`)

// expandBraces expands brace lists the way the shell does
// (terraform.{tfstate,backup}), with a bound on the number of results.
func expandBraces(w string) []string {
	out := []string{w}
	for range 4 {
		var next []string
		changed := false
		for _, s := range out {
			loc := braceRE.FindStringSubmatchIndex(s)
			if loc == nil {
				next = append(next, s)
				continue
			}
			changed = true
			for _, alt := range strings.Split(s[loc[2]:loc[3]], ",") {
				next = append(next, s[:loc[0]]+alt+s[loc[1]:])
			}
		}
		out = next
		if !changed || len(out) > 64 {
			break
		}
	}
	return out
}

// secretPrinters names Terraform commands whose output carries secrets that
// tf_state and tf_plan mask.
func secretPrinters(an shellsafe.Analysis) []string {
	var out []string
	for _, c := range an.Commands {
		if len(c.Args) < 2 {
			continue
		}
		prog := filepath.Base(c.Args[0])
		if prog != "terraform" && prog != "tofu" && prog != "terragrunt" {
			continue
		}
		var rest []string
		for _, a := range c.Args[1:] {
			if !strings.HasPrefix(a, "-") {
				rest = append(rest, a)
			}
		}
		flags := strings.Join(c.Args[1:], " ")
		switch {
		case len(rest) >= 2 && rest[0] == "state" && rest[1] == "pull":
			out = append(out, prog+" state pull prints the whole state, secrets included (use tf_state)")
		case len(rest) >= 1 && rest[0] == "show":
			out = append(out, prog+" show prints state or plan values, sensitive ones included (use tf_state or tf_plan)")
		case len(rest) >= 1 && rest[0] == "output" && (strings.Contains(flags, "-json") || strings.Contains(flags, "-raw")):
			out = append(out, prog+" output -json and -raw print sensitive outputs in clear text")
		}
	}
	return out
}

// hideProtectedLines removes output lines that a search printed from
// protected files ("terraform.tfstate:12: ..."), so a recursive grep over
// the project does not hand state or keys to the model.
func hideProtectedLines(env *Env, out string) string {
	if env == nil || env.Protected == nil || !strings.Contains(out, ":") {
		return out
	}
	lines := strings.Split(out, "\n")
	kept := lines[:0]
	hidden := 0
	for _, l := range lines {
		if i := strings.IndexByte(l, ':'); i > 0 && i < 512 && !strings.ContainsAny(l[:i], " \t") {
			p := resolveWord(l[:i], env.WorkDir, "")
			if p != "" && env.Protected(p) {
				hidden++
				continue
			}
		}
		kept = append(kept, l)
	}
	if hidden == 0 {
		return out
	}
	return strings.Join(kept, "\n") + "\n[" + strconv.Itoa(hidden) + " line(s) from protected files (state, credentials, keys) hidden; use tf_state for state]"
}

// unescape removes shell backslash escapes from an unquoted word.
func unescape(w string) string {
	var b strings.Builder
	escaped := false
	for _, r := range w {
		if r == '\\' && !escaped {
			escaped = true
			continue
		}
		escaped = false
		b.WriteRune(r)
	}
	return b.String()
}
