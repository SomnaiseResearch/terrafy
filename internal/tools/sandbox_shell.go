package tools

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode"

	"github.com/SomnaiseResearch/terrafy/internal/shellsafe"
)

// ShellSandbox confines shell commands at the operating system level, so
// they cannot read Terraform state or private keys however they build the
// path at run time: the static checks of a command's text are the first
// line, this is the second. It uses sandbox-exec on macOS; elsewhere only
// the static checks apply.
type ShellSandbox struct {
	program string // sandbox-exec
	profile string // SBPL profile
}

// NewShellSandbox returns a sandbox that denies reading files matching
// the given protected patterns, or nil when the platform has none.
// Locations that tools read legitimately (cloud CLI credentials, .env
// files that applications load) stay readable; the static checks still
// ask before a command names them.
func NewShellSandbox(protected []string) *ShellSandbox {
	if runtime.GOOS != "darwin" {
		return nil
	}
	prog, err := exec.LookPath("sandbox-exec")
	if err != nil {
		return nil
	}
	var rules []string
	for _, p := range protected {
		if sandboxExempt(p) {
			continue
		}
		rules = append(rules, `(regex #"`+globToSandboxRegex(p)+`")`)
	}
	if len(rules) == 0 {
		return nil
	}
	profile := "(version 1)\n(allow default)\n(deny file-read* file-write*\n  " + strings.Join(rules, "\n  ") + ")\n"
	return &ShellSandbox{program: prog, profile: profile}
}

// sandboxExempt reports protected patterns that SDKs and applications read
// on their own: credentials of the cloud CLIs and .env files.
func sandboxExempt(pattern string) bool {
	p := strings.ToLower(pattern)
	return strings.Contains(p, ".aws/") || strings.Contains(p, ".azure") || strings.Contains(p, "gcloud") ||
		strings.Contains(p, ".env")
}

// Profile returns the SBPL profile (for tests and doctor).
func (s *ShellSandbox) Profile() string { return s.profile }

// unconfined are programs that read state or keys as their job: Terraform
// reads the state, git and ssh read the user's keys. Commands that run them
// keep only the static checks.
var unconfined = map[string]bool{
	"terraform": true, "tofu": true, "terragrunt": true,
	"git": true, "ssh": true, "scp": true, "sftp": true, "rsync": true, "ssh-add": true, "ssh-keygen": true,
}

// Command returns the program and arguments that run command in the
// shell, confined unless it runs a program that needs state or keys.
func (s *ShellSandbox) Command(shell, command string) (string, []string) {
	if s == nil || needsUnconfined(command) {
		return shell, []string{"-c", command}
	}
	return s.program, []string{"-p", s.profile, shell, "-c", command}
}

// needsUnconfined reports whether a command line runs a program that
// needs state or keys, with nothing else in it that could read files the
// static check does not see. The other commands must be read-only (or only
// write: tee, mkdir, touch) with every word fixed before they run. So
// `git status; python3 -c "..."` stays confined: the script could build a
// path to the state at run time, and confinement covers the whole line.
func needsUnconfined(command string) bool {
	an := shellsafe.Analyze(command, shellsafe.Options{})
	if an.Unparsed {
		return false
	}
	need := false
	for _, c := range an.Commands {
		if len(c.Args) == 0 {
			continue
		}
		name := filepath.Base(c.Args[0])
		if unconfined[name] {
			need = true
			continue
		}
		if !c.AllKnown || (c.Risk != shellsafe.Safe && !writeOnly[name]) {
			return false
		}
	}
	return need
}

// writeOnly programs create files but read none.
var writeOnly = map[string]bool{"tee": true, "mkdir": true, "touch": true}

// globToSandboxRegex turns a protected glob (**/*.tfstate) into the
// regular expression an SBPL rule matches absolute paths with. Letters
// match in both cases, because macOS file names are case-insensitive.
func globToSandboxRegex(p string) string {
	var b strings.Builder
	b.WriteString("^")
	if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "**") {
		b.WriteString("(.*/)?") // a relative pattern matches below any directory
	}
	for i := 0; i < len(p); {
		switch {
		case strings.HasPrefix(p[i:], "**/"):
			b.WriteString("(.*/)?")
			i += 3
		case strings.HasPrefix(p[i:], "**"):
			b.WriteString(".*")
			i += 2
		case p[i] == '*':
			b.WriteString("[^/]*")
			i++
		case p[i] == '?':
			b.WriteString("[^/]")
			i++
		default:
			r := rune(p[i])
			if unicode.IsLetter(r) {
				b.WriteString("[" + string(unicode.ToLower(r)) + string(unicode.ToUpper(r)) + "]")
			} else {
				b.WriteString(regexp.QuoteMeta(string(p[i])))
			}
			i++
		}
	}
	b.WriteString("$")
	return b.String()
}
