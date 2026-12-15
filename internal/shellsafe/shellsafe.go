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
	Risk    Risk
	Reason  string
}

// Analysis is the classification of a full command line.
type Analysis struct {
	Risk     Risk
	Reasons  []string
	Commands []Command
	// Terraform is true when a terraform-like binary is invoked.
	Terraform bool
	// Apply is true when the command would change real infrastructure through Terraform.
	Apply bool
}

func (a *Analysis) raise(r Risk, reason string) {
	if r > a.Risk {
		a.Risk = r
	}
	if reason != "" && r >= Normal && !slices.Contains(a.Reasons, reason) {
		a.Reasons = append(a.Reasons, reason)
	}
}

// Analyze classifies a command line.
func Analyze(line string, opts Options) Analysis {
	var a Analysis
	file, err := syntax.NewParser().Parse(strings.NewReader(line), "")
	if err != nil {
		a.raise(Normal, "command could not be parsed")
		return a
	}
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
			cmd := commandOf(n)
			if len(cmd.Args) == 0 {
				if len(n.Assigns) > 0 {
					return true // plain variable assignment
				}
				return true
			}
			classify(&cmd, opts)
			a.Commands = append(a.Commands, cmd)
			a.raise(cmd.Risk, cmd.Reason)
			name := filepath.Base(cmd.Args[0])
			if isTerraformLike(name) {
				a.Terraform = true
				if sub := terraformSubcommand(cmd.Args); sub == "apply" || sub == "destroy" {
					a.Apply = true
				}
			}
		case *syntax.FuncDecl:
			a.raise(Normal, "defines a shell function")
		}
		return true
	})
	// Piping a download into a shell is remote code execution.
	if strings.Contains(line, "|") {
		var prevNet bool
		for _, c := range a.Commands {
			name := filepath.Base(c.Args[0])
			if prevNet && (name == "sh" || name == "bash" || name == "zsh" || name == "python" || name == "python3") {
				a.raise(Dangerous, "pipes downloaded content into an interpreter")
			}
			prevNet = name == "curl" || name == "wget"
		}
	}
	if len(a.Commands) == 0 && a.Risk == Safe && strings.TrimSpace(line) == "" {
		a.raise(Normal, "empty command")
	}
	return a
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

// commandOf extracts the literal argv of a call, skipping wrappers like
// env assignments, `env`, `time`, `nohup` and `command`.
func commandOf(c *syntax.CallExpr) Command {
	var cmd Command
	for _, w := range c.Args {
		lit := w.Lit()
		if lit == "" && len(w.Parts) > 0 {
			// Keep quoted literals: Lit() is empty for quoted words.
			var b strings.Builder
			literal := true
			for _, p := range w.Parts {
				switch pp := p.(type) {
				case *syntax.Lit:
					b.WriteString(pp.Value)
				case *syntax.SglQuoted:
					b.WriteString(pp.Value)
				case *syntax.DblQuoted:
					for _, q := range pp.Parts {
						if l, ok := q.(*syntax.Lit); ok {
							b.WriteString(l.Value)
						} else {
							literal = false
						}
					}
				default:
					literal = false
				}
			}
			lit = b.String()
			if !literal {
				cmd.Dynamic = true
				if lit == "" {
					lit = "$?"
				}
			}
		}
		cmd.Args = append(cmd.Args, lit)
	}
	// Strip wrappers.
	for len(cmd.Args) > 0 {
		switch filepath.Base(cmd.Args[0]) {
		case "env":
			cmd.Args = cmd.Args[1:]
			for len(cmd.Args) > 0 && (strings.Contains(cmd.Args[0], "=") || strings.HasPrefix(cmd.Args[0], "-")) {
				cmd.Args = cmd.Args[1:]
			}
			continue
		case "time", "nohup", "command", "builtin", "exec", "nice", "timeout":
			cmd.Args = cmd.Args[1:]
			// timeout DURATION cmd
			for len(cmd.Args) > 0 && (strings.HasPrefix(cmd.Args[0], "-") || isDuration(cmd.Args[0])) {
				cmd.Args = cmd.Args[1:]
			}
			continue
		}
		break
	}
	return cmd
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
	if c.Dynamic && strings.HasPrefix(c.Args[0], "$") {
		set(Normal, "runs a command named by a variable")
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
		if name == "awk" && strings.Contains(strings.Join(args, " "), "system(") {
			set(Normal, "awk runs commands")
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
	case "sed", "yq", "perl":
		set(Safe, "")
		if hasAnyPrefix(args, "-i", "--in-place") {
			set(Normal, name+" edits files in place")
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
	case "make", "task", "just", "python", "python3", "node", "bash", "sh", "zsh", "pwsh", "ruby":
		set(Normal, "runs a script")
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
