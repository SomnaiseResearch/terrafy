// Package shellsafe classifies shell commands by risk. It parses the command
// with a real shell parser, so pipelines, lists, subshells and command
// substitutions are all inspected, and it understands Terraform, OpenTofu,
// Terragrunt and the AWS, Azure and Google Cloud CLIs.
package shellsafe

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Risk grades a command.
type Risk int

const (
	Safe Risk = iota
	Normal
	Dangerous
	Forbidden
)

func (r Risk) String() string {
	return [...]string{"safe", "normal", "dangerous", "forbidden"}[r]
}

// Options adjusts the classification.
type Options struct {
	// AllowApply turns terraform apply/destroy from forbidden into dangerous.
	AllowApply bool
}

// Command is one simple command found in the input.
type Command struct {
	Args []string
	// Dynamic is true when some words contain expansions.
	Dynamic bool
	// AllKnown is true when every word is fixed before the command runs
	// (the opposite of Dynamic).
	AllKnown bool
	Risk     Risk
	Reason   string
	known    []bool
	apply    bool
}

func newCommand(ws []word) Command {
	c := Command{AllKnown: true}
	for _, w := range ws {
		c.Args = append(c.Args, w.val)
		c.known = append(c.known, w.known)
		if !w.known {
			c.AllKnown = false
		}
	}
	c.Dynamic = !c.AllKnown
	return c
}

// isKnown reports whether word i is fixed before the command runs.
func (c *Command) isKnown(i int) bool { return i < len(c.known) && c.known[i] }

// Analysis is the classification of a full command line.
type Analysis struct {
	// Line is the analyzed command line.
	Line     string
	Risk     Risk
	Reasons  []string
	Commands []Command
	// Terraform is true when a terraform-like binary is invoked.
	Terraform bool
	// Apply is true when the command would change real infrastructure through Terraform.
	Apply bool
	// Unparsed is true when the line has a syntax error; Commands then
	// holds only the statements before it.
	Unparsed bool
	// Secrets says why the command would show secrets from the
	// environment: printenv, jq env, $GITHUB_TOKEN.
	Secrets []string
}

func (a *Analysis) secret(reason string) {
	if !slices.Contains(a.Secrets, reason) {
		a.Secrets = append(a.Secrets, reason)
	}
}

func (a *Analysis) raise(r Risk, reason string) {
	if r > a.Risk {
		a.Risk = r
	}
	if reason != "" && r >= Normal && !slices.Contains(a.Reasons, reason) {
		a.Reasons = append(a.Reasons, reason)
	}
}

// maxDepth bounds nested shell code such as bash -c 'eval "..."'.
const maxDepth = 4

// Analyze classifies a command line.
func Analyze(line string, opts Options) Analysis {
	a := Analysis{Line: line}
	a.line(line, opts, 0)
	if len(a.Commands) == 0 && a.Risk == Safe && strings.TrimSpace(line) == "" {
		a.raise(Normal, "empty command")
	}
	return a
}

// line classifies one shell text: the command line, or code that a
// command in it runs (bash -c, eval, env -S, watch, ssh).
func (a *Analysis) line(line string, opts Options, depth int) {
	if depth > maxDepth {
		a.raise(Dangerous, "runs deeply nested shell code")
		return
	}
	file, err := syntax.NewParser().Parse(strings.NewReader(line), "")
	if err != nil {
		// bash runs the statements before a syntax error: judge those,
		// and ask for the whole line.
		file = &syntax.File{}
		for s, err := range syntax.NewParser().StmtsSeq(strings.NewReader(line)) {
			if err != nil {
				break
			}
			file.Stmts = append(file.Stmts, s)
		}
		a.Unparsed = true
		a.raise(Dangerous, "the command could not be parsed, and bash runs the lines before the error")
	}
	var top []Command
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.Redirect:
			if n.Op == syntax.RdrOut || n.Op == syntax.AppOut || n.Op == syntax.RdrAll || n.Op == syntax.AppAll || n.Op == syntax.RdrClob {
				target := wordLit(n.Word)
				if target != "/dev/null" && target != "/dev/stderr" && target != "/dev/stdout" {
					a.raise(Normal, "writes to "+displayTarget(target))
				}
			}
		case *syntax.CallExpr:
			if c, ok := a.call(wordsOf(n.Args), opts, depth, true); ok {
				top = append(top, c)
			}
		case *syntax.FuncDecl:
			a.raise(Normal, "defines a shell function")
		case *syntax.DeclClause:
			// export, declare, typeset and readonly with only flags (or
			// nothing) print variables.
			switch n.Variant.Value {
			case "export", "declare", "typeset", "readonly":
				printing := true
				for _, as := range n.Args {
					if !as.Naked || as.Name != nil || as.Value == nil || !strings.HasPrefix(as.Value.Lit(), "-") {
						printing = false
					}
				}
				if printing {
					a.secret(n.Variant.Value + " prints variables, API keys and credentials included")
				}
			}
		case *syntax.ParamExp:
			if n.Param != nil && secretVarRE.MatchString(n.Param.Value) {
				a.secret("uses $" + n.Param.Value + ", which holds a secret")
			}
		}
		return true
	})
	// Piping a download into a shell is remote code execution.
	if strings.Contains(line, "|") {
		var prevNet bool
		for _, c := range top {
			name := filepath.Base(c.Args[0])
			if prevNet && (shells[name] || name == "python" || name == "python3") {
				a.raise(Dangerous, "pipes downloaded content into an interpreter")
			}
			prevNet = name == "curl" || name == "wget"
		}
	}
}

// call classifies one simple command, the code it runs from strings
// (bash -c, eval, env -S, watch, su -c, ssh) and, when scan is set, the
// programs it runs from its arguments (find -exec, xargs, sudo and other
// wrappers).
func (a *Analysis) call(ws []word, opts Options, depth int, scan bool) (Command, bool) {
	if len(ws) == 0 {
		return Command{}, false
	}
	orig := ws
	rest, code := stripWrappers(ws)
	for _, c := range code {
		a.code(c, opts, depth)
	}
	if len(rest) == 0 {
		if filepath.Base(orig[0].val) == "env" && len(code) == 0 {
			a.secret("env without a command prints the environment, API keys and credentials included")
		}
		return Command{}, false
	}
	cmd := newCommand(rest)
	classify(&cmd, opts)
	if printsEnvironment(&cmd) {
		a.secret(cmd.Args[0] + " prints the environment, API keys and credentials included")
	}
	a.Commands = append(a.Commands, cmd)
	a.raise(cmd.Risk, cmd.Reason)
	name := filepath.Base(cmd.Args[0])
	if isTerraformLike(name) {
		a.Terraform = true
		a.Apply = a.Apply || cmd.apply
	}
	switch {
	case shells[name]:
		if c, ok := shellCode(rest); ok {
			a.code(c, opts, depth)
		}
	case name == "eval":
		a.code(joinWords(rest[1:]), opts, depth)
	case name == "watch":
		a.code(watchCode(rest), opts, depth)
	case name == "su":
		if c, ok := optionValue(rest, "-c", "--command"); ok {
			a.code(c, opts, depth)
		}
	case name == "ssh":
		if c, ok := remoteCode(rest); ok {
			a.code(c, opts, depth)
		}
	}
	if name != "echo" && name != "printf" {
		a.applyInArgs(rest, opts)
	}
	if !scan || depth >= maxDepth {
		return cmd, true
	}
	if name == "find" {
		for _, inner := range findExecs(rest) {
			a.call(inner, opts, depth+1, false)
		}
	}
	if wrappers[filepath.Base(orig[0].val)] || wrappers[name] {
		// A wrapper's options can hide the program it runs (sudo -u git rm,
		// timeout -s KILL 60 rm): judge every program in its arguments.
		for i := 1; i < len(orig); i++ {
			prog := filepath.Base(orig[i].val)
			if !orig[i].known || wrappers[prog] || !knownProgram(prog) {
				continue
			}
			a.call(orig[i:], opts, depth+1, false)
			if isTerraformLike(prog) && (name == "xargs" || name == "parallel") {
				a.raise(Dangerous, name+" passes terraform arguments from its input")
			}
		}
	}
	return cmd, true
}

// code classifies shell code a command runs; code built at run time
// cannot be judged.
func (a *Analysis) code(w word, opts Options, depth int) {
	if !w.known {
		a.raise(Dangerous, "runs shell code built at run time")
		return
	}
	a.line(w.val, opts, depth+1)
}

// applyWords are the Terraform and Terragrunt commands that change
// infrastructure.
var applyWords = map[string]bool{"apply": true, "destroy": true, "apply-all": true, "destroy-all": true}

// applyInArgs catches terraform apply run by another program
// (aws-vault exec prod -- terraform apply, docker run hashicorp/terraform
// destroy): a word naming Terraform followed by apply or destroy.
func (a *Analysis) applyInArgs(ws []word, opts Options) {
	for i := 1; i < len(ws); i++ {
		if !ws[i].known || !isTerraformLike(imageName(ws[i].val)) {
			continue
		}
		for _, w := range ws[i+1:] {
			if w.known && applyWords[w.val] {
				a.Terraform, a.Apply = true, true
				if opts.AllowApply {
					a.raise(Dangerous, "runs terraform "+w.val+", which changes real infrastructure")
				} else {
					a.raise(Forbidden, "runs terraform "+w.val+", which changes real infrastructure; only the local sandbox is applied to (sandbox_apply)")
				}
				return
			}
		}
	}
}

// imageName reduces a program path or container image
// (hashicorp/terraform:1.9) to its base name.
func imageName(v string) string {
	v = filepath.Base(v)
	if i := strings.IndexByte(v, ':'); i > 0 {
		v = v[:i]
	}
	if v == "opentofu" {
		return "tofu"
	}
	return v
}

// findExecs returns the commands find runs with -exec, -execdir, -ok and
// -okdir; the {} placeholder is not known before find runs.
func findExecs(args []word) [][]word {
	var out [][]word
	for i := 1; i < len(args); i++ {
		switch args[i].val {
		case "-exec", "-execdir", "-ok", "-okdir":
			var inner []word
			for i++; i < len(args) && args[i].val != ";" && args[i].val != "+"; i++ {
				w := args[i]
				if strings.Contains(w.val, "{}") {
					w.known = false
				}
				inner = append(inner, w)
			}
			if len(inner) > 0 {
				out = append(out, inner)
			}
		}
	}
	return out
}

// watchCode returns the command watch runs in a shell.
func watchCode(args []word) word {
	i := 1
	for i < len(args) && strings.HasPrefix(args[i].val, "-") {
		if args[i].val == "-n" || args[i].val == "--interval" {
			i++
		}
		i++
	}
	if i >= len(args) {
		return word{"", true}
	}
	return joinWords(args[i:])
}

// optionValue returns the value of the first of names (-c x, --command=x).
func optionValue(args []word, names ...string) (word, bool) {
	for i := 1; i < len(args); i++ {
		for _, n := range names {
			if args[i].val == n && i+1 < len(args) {
				return args[i+1], true
			}
			if v, ok := strings.CutPrefix(args[i].val, n+"="); ok && strings.HasPrefix(n, "--") {
				return word{v, args[i].known}, true
			}
		}
	}
	return word{}, false
}

// classified are programs with their own rules below.
var classified = map[string]bool{
	"find": true, "sort": true, "sed": true, "yq": true, "perl": true, "git": true, "rm": true, "rmdir": true,
	"unlink": true, "mv": true, "cp": true, "mkdir": true, "touch": true, "ln": true, "install": true, "rsync": true,
	"tee": true, "patch": true, "truncate": true, "chmod": true, "chown": true, "chgrp": true, "sudo": true,
	"su": true, "doas": true, "curl": true, "wget": true, "http": true, "nc": true, "ncat": true, "telnet": true,
	"ssh": true, "scp": true, "sftp": true, "ftp": true, "aws": true, "az": true, "gcloud": true, "gsutil": true,
	"bq": true, "kubectl": true, "oc": true, "helm": true, "docker": true, "podman": true, "brew": true, "pip": true,
	"pip3": true, "npm": true, "pnpm": true, "yarn": true, "apt": true, "apt-get": true, "yum": true, "dnf": true,
	"gem": true, "cargo": true, "go": true, "uv": true, "pipx": true, "make": true, "task": true, "just": true,
	"python": true, "python3": true, "node": true, "pwsh": true, "ruby": true, "kill": true, "pkill": true,
	"killall": true, "eval": true, "source": true, ".": true, "xargs": true, "watch": true,
}

// knownProgram reports whether name is a program the classifier judges.
func knownProgram(name string) bool {
	return readOnly[name] || classified[name] || shells[name] || isTerraformLike(name) ||
		forbiddenCmds[name] != "" || strings.HasPrefix(name, "mkfs.")
}

func displayTarget(t string) string {
	if t == "" {
		return "a file"
	}
	return t
}

func wordLit(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	return w.Lit()
}

func isDuration(s string) bool {
	if s == "" {
		return false
	}
	return strings.Trim(s, "0123456789.smhd") == ""
}

var readOnly = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true, "wc": true, "grep": true, "egrep": true, "fgrep": true,
	"rg": true, "tree": true, "pwd": true, "echo": true, "printf": true, "which": true, "whoami": true, "date": true,
	"uname": true, "stat": true, "file": true, "du": true, "df": true, "diff": true, "cmp": true, "uniq": true,
	"cut": true, "tr": true, "jq": true, "column": true, "basename": true, "dirname": true, "realpath": true,
	"readlink": true, "true": true, "false": true, "test": true, "[": true, "sha256sum": true, "shasum": true,
	"md5": true, "md5sum": true, "hostname": true, "id": true, "type": true, "nl": true, "less": true, "more": true,
	"cd": true, "seq": true, "sleep": true, "comm": true, "paste": true, "fold": true, "expand": true, "awk": true,
	"tac": true, "rev": true, "base64": true, "xxd": true, "od": true, "hexdump": true, "ps": true,
	"tflint": true, "trivy": true, "checkov": true, "tfsec": true, "kics": true, "terrascan": true, "conftest": true,
	"opa": true, "terraform-docs": true, "infracost": true, "tfenv": true, "tfswitch": true, "graphviz": true, "dot": true,
}

var forbiddenCmds = map[string]string{
	"mkfs": "formats a filesystem", "dd": "writes raw devices", "shutdown": "shuts the machine down",
	"reboot": "reboots the machine", "halt": "halts the machine", "fdisk": "partitions disks", "diskutil": "manages disks",
}

func classify(c *Command, opts Options) {
	name := filepath.Base(c.Args[0])
	args := c.Args[1:]
	set := func(r Risk, reason string) {
		if r >= c.Risk {
			c.Risk = r
			c.Reason = reason
		}
	}
	if !c.isKnown(0) {
		set(Dangerous, "runs a command whose name is computed at run time")
		return
	}
	if why, ok := forbiddenCmds[name]; ok {
		set(Forbidden, name+" "+why)
		return
	}
	if strings.HasPrefix(name, "mkfs.") || strings.HasPrefix(name, "newfs") {
		set(Forbidden, name+" formats a filesystem")
		return
	}
	switch {
	case isTerraformLike(name):
		classifyTerraform(c, opts)
		return
	case readOnly[name]:
		set(Safe, "")
		if name == "tflint" && slices.Contains(args, "--fix") {
			set(Normal, "tflint --fix rewrites files")
		}
		if name == "awk" && !awkSafe(c) {
			set(Normal, "awk runs commands, writes files or reads the environment with this program")
		}
		if name == "terraform-docs" && hasAnyPrefix(args, "--output-file", "--output-mode") {
			set(Normal, "terraform-docs writes files")
		}
		if name == "infracost" {
			set(Normal, "infracost sends resource data to the Infracost pricing API")
		}
		return
	}
	switch name {
	case "find":
		set(Safe, "")
		for _, a := range args {
			switch a {
			case "-delete":
				set(Dangerous, "find -delete removes files")
			case "-exec", "-execdir", "-ok", "-okdir":
				set(Normal, "find runs commands on matches")
			}
		}
	case "sort":
		set(Safe, "")
		if hasAnyPrefix(args, "-o", "--output") {
			set(Normal, "sort writes a file")
		}
	case "sed", "yq":
		set(Safe, "")
		if hasAnyPrefix(args, "-i", "--in-place") {
			set(Normal, name+" edits files in place")
		} else if name == "sed" && !sedSafe(c) {
			set(Normal, "sed can run commands or read and write files with this script")
		}
	case "git":
		classifyGit(c)
	case "rm", "rmdir", "unlink":
		set(Normal, "deletes files")
		for _, a := range args {
			if strings.HasPrefix(a, "-") && strings.ContainsAny(a, "rRf") || a == "--recursive" || a == "--force" {
				set(Dangerous, "deletes files recursively or forcibly")
			}
			if a == "/" || a == "~" || a == "*" || a == "." || a == ".." || strings.HasPrefix(a, "/*") {
				set(Forbidden, "deletes a whole directory tree like "+a)
			}
		}
	case "mv", "cp", "mkdir", "touch", "ln", "install", "rsync", "tee", "patch", "truncate":
		set(Normal, "changes files")
	case "chmod", "chown", "chgrp":
		set(Normal, "changes file permissions")
		if slices.Contains(args, "-R") && slices.Contains(args, "777") {
			set(Dangerous, "makes files world-writable recursively")
		}
	case "sudo", "su", "doas":
		set(Dangerous, "runs with elevated privileges")
	case "curl", "wget", "http", "nc", "ncat", "telnet", "ssh", "scp", "sftp", "ftp":
		set(Normal, "contacts the network")
		if name == "curl" && hasAnyPrefix(args, "-X", "--request", "-d", "--data", "-T", "--upload-file", "-F", "--form") {
			set(Normal, "sends data over the network")
		}
	case "aws":
		classifyAWS(c)
	case "az":
		classifyAzure(c)
	case "gcloud", "gsutil", "bq":
		classifyGCloud(c)
	case "kubectl", "oc":
		classifyKubectl(c)
	case "helm":
		if len(args) > 0 && slices.Contains([]string{"list", "ls", "status", "get", "show", "template", "lint", "version", "search", "history"}, args[0]) {
			set(Safe, "")
		} else {
			set(Dangerous, "helm changes a cluster")
		}
	case "docker", "podman":
		if len(args) > 0 && slices.Contains([]string{"ps", "images", "inspect", "logs", "version", "info"}, args[0]) {
			set(Safe, "")
		} else if len(args) > 1 && (args[0] == "volume" || args[0] == "system" || args[0] == "network" || args[0] == "image" || args[0] == "container") &&
			slices.Contains([]string{"ls", "list", "inspect", "df", "info"}, args[1]) {
			set(Safe, "")
		} else if len(args) > 0 && (args[0] == "rm" || args[0] == "rmi" || args[0] == "system" || args[0] == "volume") {
			set(Dangerous, "removes containers, images or volumes")
		} else if len(args) > 0 && (args[0] == "exec" || args[0] == "cp" || args[0] == "attach") {
			set(Dangerous, "reaches into a running container, which may be another project's")
		} else {
			set(Normal, "runs containers")
		}
	case "brew", "pip", "pip3", "npm", "pnpm", "yarn", "apt", "apt-get", "yum", "dnf", "gem", "cargo", "go", "uv", "pipx":
		set(Normal, "runs a package manager or build tool")
		if len(args) > 0 && slices.Contains([]string{"install", "uninstall", "remove", "add", "upgrade", "update"}, args[0]) {
			set(Normal, "installs or removes packages")
		}
	case "make", "task", "just", "python", "python3", "node", "pwsh", "ruby", "perl",
		"bash", "sh", "zsh", "dash", "ksh", "mksh", "fish", "ash", "busybox":
		set(Normal, "runs a script")
	case "watch":
		set(Normal, "runs a command repeatedly")
	case "kill", "pkill", "killall":
		set(Normal, "stops processes")
	case "eval", "source", ".":
		set(Normal, "evaluates dynamic code")
	case "xargs":
		set(Normal, "runs commands built from input")
	default:
		set(Normal, "runs "+name)
	}
}

func hasAnyPrefix(args []string, prefixes ...string) bool {
	for _, a := range args {
		for _, p := range prefixes {
			if a == p || strings.HasPrefix(a, p+"=") || (len(p) == 2 && strings.HasPrefix(a, p) && p[0] == '-' && p[1] != '-') {
				return true
			}
		}
	}
	return false
}

func isTerraformLike(name string) bool {
	switch name {
	case "terraform", "tofu", "terragrunt", "tf":
		return true
	}
	return false
}

// terraformSubcommand returns the subcommand after global flags such as -chdir.
func terraformSubcommand(args []string) string {
	rest := subcommandArgs(args)
	if len(rest) == 0 {
		return ""
	}
	// terragrunt run-all <cmd> / terragrunt run -- <cmd>
	if filepath.Base(args[0]) == "terragrunt" {
		for i, a := range rest {
			if a == "run-all" || a == "run" || a == "--" || a == "--all" {
				continue
			}
			return rest[i]
		}
	}
	return rest[0]
}

func subcommandArgs(args []string) []string {
	rest := args[1:]
	for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
		rest = rest[1:]
	}
	return rest
}

func classifyTerraform(c *Command, opts Options) {
	set := func(r Risk, reason string) {
		if r >= c.Risk {
			c.Risk = r
			c.Reason = reason
		}
	}
	tool := filepath.Base(c.Args[0])
	rest := subcommandArgs(c.Args)
	sub := terraformSubcommand(c.Args)
	var subArgs []string
	if len(rest) > 1 {
		subArgs = rest[1:]
	}
	// Any word naming apply or destroy counts, not only the subcommand:
	// Terragrunt takes flags with values (--working-dir x apply), and
	// run-all, run --all and stack run put the command later.
	for i, a := range c.Args[1:] {
		if c.isKnown(i+1) && applyWords[a] {
			sub = "apply"
			if a != "apply-all" {
				sub = a
			}
			if a == "destroy-all" {
				sub = "destroy"
			}
			break
		}
		if !c.isKnown(i+1) && !strings.HasPrefix(a, "-") && sub != "apply" && sub != "destroy" {
			// A word the shell computes could be the subcommand.
			set(Dangerous, tool+" runs a subcommand that is computed at run time")
		}
	}
	switch sub {
	case "", "version", "-version", "help", "-help", "validate", "providers", "show", "graph", "output",
		"console", "metadata", "modules", "hclfmt", "render-json", "info", "terragrunt-info", "output-module-groups":
		set(Safe, "")
		if sub == "providers" && len(subArgs) > 0 && (subArgs[0] == "lock" || subArgs[0] == "mirror") {
			set(Normal, tool+" providers "+subArgs[0]+" downloads providers")
		}
	case "fmt":
		if hasAnyPrefix(subArgs, "-check") {
			set(Safe, "")
		} else {
			set(Normal, tool+" fmt rewrites files")
		}
	case "init", "get":
		set(Normal, tool+" "+sub+" downloads providers and modules")
	case "plan":
		set(Normal, tool+" plan reads remote state and cloud APIs")
	case "test":
		set(Normal, tool+" test may create real resources unless every run uses command = plan or mocks")
	case "workspace":
		if len(subArgs) > 0 && (subArgs[0] == "list" || subArgs[0] == "show") {
			set(Safe, "")
		} else if len(subArgs) > 0 && subArgs[0] == "delete" {
			set(Dangerous, tool+" workspace delete removes a workspace and its state")
		} else {
			set(Normal, tool+" workspace changes the active workspace")
		}
	case "state":
		if len(subArgs) > 0 && (subArgs[0] == "list" || subArgs[0] == "show") {
			set(Safe, "")
		} else if len(subArgs) > 0 && subArgs[0] == "pull" {
			set(Normal, tool+" state pull prints the full state including secrets")
		} else {
			set(Dangerous, tool+" state "+strings.Join(subArgs[:min(1, len(subArgs))], "")+" changes the state file")
		}
	case "import", "taint", "untaint", "force-unlock", "refresh":
		set(Dangerous, tool+" "+sub+" changes the state file")
	case "apply", "destroy":
		c.apply = true
		if opts.AllowApply {
			set(Dangerous, tool+" "+sub+" changes real infrastructure")
		} else {
			set(Forbidden, fmt.Sprintf("%s %s changes real infrastructure; only the local sandbox is applied to (sandbox_apply). Set permissions.allow_apply = true to unlock real applies", tool, sub))
		}
	default:
		set(Normal, tool+" "+sub)
	}
}

func classifyGit(c *Command) {
	set := func(r Risk, reason string) {
		if r >= c.Risk {
			c.Risk = r
			c.Reason = reason
		}
	}
	args := c.Args[1:]
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if args[0] == "-C" && len(args) > 1 {
			args = args[2:]
			continue
		}
		args = args[1:]
	}
	if len(args) == 0 {
		set(Safe, "")
		return
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "status", "diff", "log", "show", "blame", "rev-parse", "ls-files", "describe", "shortlog", "grep", "remote", "config":
		set(Safe, "")
		if sub == "config" && !hasAnyPrefix(rest, "--get", "--list", "-l") {
			set(Normal, "git config changes settings")
		}
		if sub == "remote" && len(rest) > 0 && rest[0] != "-v" && rest[0] != "show" {
			set(Normal, "git remote changes remotes")
		}
	case "branch", "tag":
		set(Safe, "")
		if len(rest) > 0 {
			set(Normal, "git "+sub+" changes refs")
		}
		if hasAnyPrefix(rest, "-D", "-d", "--delete") {
			set(Dangerous, "git "+sub+" deletes refs")
		}
	case "add", "commit", "checkout", "switch", "restore", "stash", "merge", "rebase", "cherry-pick", "pull", "fetch", "mv", "rm", "init", "clone", "worktree":
		set(Normal, "git "+sub+" changes the repository")
		if sub == "checkout" && slices.Contains(rest, "--") || sub == "restore" {
			set(Dangerous, "git "+sub+" discards working tree changes")
		}
	case "push":
		set(Normal, "git push publishes commits")
		if hasAnyPrefix(rest, "--force", "-f", "--force-with-lease", "--delete") || slices.ContainsFunc(rest, func(s string) bool { return strings.HasPrefix(s, "+") || strings.HasPrefix(s, ":") }) {
			set(Dangerous, "git push rewrites or deletes remote history")
		}
	case "reset":
		set(Normal, "git reset moves HEAD")
		if slices.Contains(rest, "--hard") {
			set(Dangerous, "git reset --hard discards changes")
		}
	case "clean":
		set(Dangerous, "git clean deletes untracked files")
	default:
		set(Normal, "git "+sub)
	}
}

var readVerbs = []string{"describe", "list", "get", "show", "ls", "search", "lookup", "head", "query", "preview", "estimate", "validate", "check", "account", "version", "help", "wait", "info"}
var writeVerbs = []string{"create", "delete", "remove", "put", "update", "modify", "set", "attach", "detach", "associate", "disassociate", "run", "start", "stop", "terminate", "reboot", "deploy", "import", "add", "enable", "disable", "tag", "untag", "invoke", "publish", "send", "upload", "copy", "restore", "reset", "revoke", "authorize", "register", "deregister", "apply", "replace", "cancel", "purge", "rotate", "grant", "assign", "move", "sync", "rm", "mv", "cp", "mb", "rb", "scale", "resize", "patch"}

func verbOf(word string) string {
	w := strings.ToLower(word)
	for _, sep := range []string{"-", "_"} {
		if i := strings.Index(w, sep); i > 0 {
			return w[:i]
		}
	}
	return w
}

func classifyCloudOp(c *Command, ops []string, cli string) {
	set := func(r Risk, reason string) {
		if r >= c.Risk {
			c.Risk = r
			c.Reason = reason
		}
	}
	if len(ops) == 0 {
		set(Safe, "")
		return
	}
	// Sensitive reads print secrets.
	joined := strings.ToLower(strings.Join(c.Args, " "))
	for _, s := range []string{"get-secret-value", "--with-decryption", "secrets versions access", "keyvault secret show", "get-password", "print-access-token", "print-identity-token", "get-login-password", "credentials"} {
		if strings.Contains(joined, s) {
			set(Normal, cli+" reads secrets")
			return
		}
	}
	for i := len(ops) - 1; i >= 0; i-- {
		v := verbOf(ops[i])
		if slices.Contains(readVerbs, v) {
			set(Safe, "")
			return
		}
		if slices.Contains(writeVerbs, v) {
			set(Dangerous, cli+" "+strings.Join(ops, " ")+" changes cloud resources outside Terraform")
			return
		}
	}
	set(Normal, cli+" "+strings.Join(ops, " "))
}

func positional(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			// skip "--flag value" pairs conservatively when the value is not a flag
			if !strings.Contains(a, "=") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") && len(out) >= 2 {
				i++
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

func classifyAWS(c *Command) {
	pos := positional(c.Args[1:])
	if len(pos) >= 1 && pos[0] == "s3" {
		if len(pos) >= 2 && (pos[1] == "ls" || pos[1] == "presign") {
			c.Risk, c.Reason = Safe, ""
			return
		}
		c.Risk, c.Reason = Dangerous, "aws s3 "+strings.Join(pos[1:min(2, len(pos))], "")+" changes S3 objects"
		return
	}
	if len(pos) >= 2 && pos[0] == "sts" && pos[1] == "get-caller-identity" {
		c.Risk, c.Reason = Safe, ""
		return
	}
	if len(pos) >= 2 && pos[0] == "configure" {
		c.Risk, c.Reason = Normal, "aws configure changes local credentials"
		return
	}
	if len(pos) >= 2 {
		classifyCloudOp(c, pos[1:2], "aws "+pos[0])
		return
	}
	classifyCloudOp(c, pos, "aws")
}

func classifyAzure(c *Command) {
	pos := positional(c.Args[1:])
	if len(pos) > 0 && (pos[0] == "login" || pos[0] == "logout") {
		c.Risk, c.Reason = Normal, "az "+pos[0]+" changes the session"
		return
	}
	classifyCloudOp(c, pos, "az")
}

func classifyGCloud(c *Command) {
	pos := positional(c.Args[1:])
	if filepath.Base(c.Args[0]) == "gsutil" {
		if len(pos) > 0 && (pos[0] == "ls" || pos[0] == "cat" || pos[0] == "du" || pos[0] == "stat") {
			c.Risk, c.Reason = Safe, ""
		} else {
			c.Risk, c.Reason = Dangerous, "gsutil changes Cloud Storage objects"
		}
		return
	}
	if len(pos) > 0 && pos[0] == "auth" {
		if len(pos) > 1 && (pos[1] == "list" || strings.HasPrefix(pos[1], "print")) {
			classifyCloudOp(c, pos[1:], "gcloud auth")
			return
		}
		c.Risk, c.Reason = Normal, "gcloud auth changes the session"
		return
	}
	if len(pos) > 0 && pos[0] == "config" {
		if len(pos) > 1 && (pos[1] == "list" || pos[1] == "get-value" || pos[1] == "get") {
			c.Risk, c.Reason = Safe, ""
			return
		}
		c.Risk, c.Reason = Normal, "gcloud config changes settings"
		return
	}
	classifyCloudOp(c, pos, "gcloud")
}

func classifyKubectl(c *Command) {
	pos := positional(c.Args[1:])
	if len(pos) == 0 {
		c.Risk, c.Reason = Safe, ""
		return
	}
	switch pos[0] {
	case "get", "describe", "logs", "top", "explain", "version", "api-resources", "api-versions", "cluster-info", "diff", "auth":
		c.Risk, c.Reason = Safe, ""
	case "config":
		c.Risk, c.Reason = Normal, "kubectl config changes the local kubeconfig"
	default:
		c.Risk, c.Reason = Dangerous, "kubectl "+pos[0]+" changes the cluster"
	}
}
