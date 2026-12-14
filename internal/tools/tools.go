// Package tools is the boundary between the model and local or remote effects.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SomnaiseResearch/terra/internal/policy"
	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/SomnaiseResearch/terra/internal/runner"
	"github.com/SomnaiseResearch/terra/internal/scan"
	"github.com/SomnaiseResearch/terra/internal/tf"
)

type Definition struct{ Name, Description, Args string }

var Definitions = []Definition{
	{"inspect", "Current module map, provider locks, dependencies and security findings. Includes pending edits.", ""},
	{"list", "List visible source files.", ""},
	{"read", "Read a source file from the proposal. Optionally start at a matching line (anchor).", "path anchor?"},
	{"grep", "Find literal text in visible source files.", "query"},
	{"create_resource", "Add a resource. Example arguments: path=main.tf, type=terraform_data, label=marker, attributes is a JSON object of literal inputs. Type always includes its provider prefix. Use stage for references.", "path type label attributes"},
	{"stage", "Stage a unique exact text replacement in code, tests, docs or HCL. For a new file old must be empty. Keep Terraform files syntactically valid. Changes wait for user review.", "path old new"},
	{"rename_resource", "Rename a root managed resource and rewrite references. Adds a moved block. Supply from=type.name and new=bare_name.", "from new"},
	{"plan_policy", "When the user supplies a saved plan JSON in the workspace, run embedded plan policies locally. Returns only criteria and verdicts.", "path"},
	{"controls", "List AWS research policy criteria or Azure/GCP hardening checks for the resource type. Use before writing cloud code. This is guidance, not a plan verdict.", "name"},
	{"impact", "Compare proposed address removals, moves and count or for_each transitions against the original project.", ""},
	{"diff", "Show current proposal as a unified diff.", ""},
	{"draft", "Generate typed HCL from required fields of an installed schema. Choose a short local label. Adapt to existing inputs and security requirements, then stage.", "provider kind name label"},
	{"schema", "Query installed provider schema. provider=hashicorp/aws, kind=resource or data, name=aws_s3_bucket.", "provider kind name"},
	{"docs", "Find versioned HashiCorp provider docs. Uses project lock or an explicit exact version when unlocked. Use full type name. Optional anchor selects a section.", "provider kind name version? anchor?"},
	{"review", "Review proposed HCL. Use tool=all for all scanners, test for explicit plan-only tests, or one of tflint trivy checkov tfsec terrascan kics gitleaks conftest. Check every tool status.", "tool"},
	{"verify_fresh", "For an uninitialized proposal, download dependencies using terraform init with the backend disabled, then verify in a disposable copy.", ""},
	{"verify", "Run terraform fmt -check and validate -json in a temporary copy of the proposed root. May execute provider plugins.", ""},
	{"web_search", "Search the public web with Brave. Use only public terms.", "query"},
	{"cloud", "Inspect active CLI context. provider is aws, azure or gcp.", "provider"},
	{"run_tests", "Build, lint or test the proposed code in a temporary copy of visible sources, including pending files. Host shell, no sandbox. Excludes Git metadata and installed dependencies.", "command"},
	{"shell", "Execute a reviewed /bin/sh command on the real working tree, outside the proposal. Do not edit files or deploy with it.", "command"},
}

func (d Definition) Parameters() any {
	props := map[string]any{}
	required := []string{}
	for _, field := range strings.Fields(d.Args) {
		name := strings.TrimSuffix(field, "?")
		props[name] = map[string]string{"type": "string"}
		if name == "attributes" {
			props[name] = map[string]any{"type": "object", "additionalProperties": true}
		}
		if field == name {
			required = append(required, name)
		}
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}
func (d Definition) Schema() any {
	return map[string]any{"type": "function", "function": map[string]any{"name": d.Name, "description": d.Description, "parameters": d.Parameters()}}
}

type Kit struct {
	Project  *project.Project
	Approve  func(action, detail string) bool
	Log      func(string, string)
	Revision int
	Checked  int
	Verdict  string
}

func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf)) {
			return '�'
		}
		return r
	}, s)
}
func Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "\n[truncated]"
}
func excerpt(s, anchor string) (string, error) {
	if anchor != "" {
		i := strings.Index(s, anchor)
		if i < 0 {
			return "", errors.New("anchor not found")
		}
		s = s[strings.LastIndex(s[:i], "\n")+1:]
	}
	return Clip(s, 18000), nil
}
func (k *Kit) ask(action, detail string) bool {
	return k.Approve != nil && k.Approve(action, Clean(detail))
}

func Report(fs []tf.Finding) string {
	if len(fs) == 0 {
		return "No findings from built-in checks. Dynamic expressions may require review."
	}
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintln(&b, f.String())
	}
	return b.String()
}

func (k *Kit) Context() string {
	index, fs, err := tf.Inspect(k.Project)
	if err != nil {
		return "Inspection failed: " + err.Error()
	}
	return Clip(index, 8500) + "\n" + Clip(Report(fs), 4000)
}

func (k *Kit) Call(ctx context.Context, name, raw string) string {
	args := map[string]string{}
	if name == "create_resource" {
		var parts map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &parts) != nil {
			return "Error: expected a JSON object"
		}
		for key, val := range parts {
			var s string
			if json.Unmarshal(val, &s) != nil {
				s = string(val)
			}
			args[key] = s
		}
	} else if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return "Error: supply a JSON object of string arguments."
	}
	for _, d := range Definitions {
		if d.Name != name {
			continue
		}
		for _, field := range strings.Fields(d.Args) {
			if _, ok := args[field]; !ok && !strings.HasSuffix(field, "?") {
				return "Error: missing " + field
			}
		}
		if k.Log != nil {
			k.Log(name, Clean(tf.Redact(Clip(args["path"]+args["provider"]+" "+args["name"]+args["type"]+" "+args["label"], 100))))
		}
		result, err := k.run(ctx, name, args)
		if err != nil {
			result = "Error: " + err.Error()
		}
		return Clip(Clean(tf.Redact(result)), 20000)
	}
	return "Error: unknown tool"
}

func (k *Kit) run(ctx context.Context, name string, a map[string]string) (string, error) {
	p := k.Project
	denied := errors.New("user approval unavailable or declined, do not retry or bypass")
	switch name {
	case "inspect":
		return k.Context(), nil
	case "list", "grep":
		paths, err := p.Files(false)
		if err != nil {
			return "", err
		}
		if name == "list" {
			return strings.Join(paths, "\n"), nil
		}
		if a["query"] == "" {
			return "", errors.New("empty search")
		}
		var out strings.Builder
		for _, path := range paths {
			src, err := safeSource(p, path)
			if err != nil {
				continue
			}
			for i, line := range strings.Split(src, "\n") {
				if strings.Contains(line, a["query"]) {
					fmt.Fprintf(&out, "%s:%d %s\n", path, i+1, Clip(line, 500))
				}
			}
			if out.Len() > 18000 {
				break
			}
		}
		return out.String(), nil
	case "read":
		src, err := safeSource(p, a["path"])
		if err != nil {
			return "", err
		}
		return excerpt(src, a["anchor"])
	case "stage", "rename_resource", "create_resource":
		return k.Edit(name, a)
	case "plan_policy":
		if !k.ask("Review a saved plan locally and share the verdicts", a["path"]) {
			return "", denied
		}
		plan, err := p.OpenPlan(a["path"])
		if err != nil {
			return "", err
		}
		defer plan.Close()
		reports, err := policy.Evaluate(ctx, plan)
		if err != nil {
			return "", err
		}
		return policy.Format(reports), nil
	case "controls":
		return policy.Guidance(a["name"])
	case "impact":
		return tf.Impact(p)
	case "diff":
		return k.SafeDiff(), nil
	case "review":
		if !k.ask("Review proposed files with "+a["tool"], "This can execute plugins, contact remote services or read cloud data.") {
			return "", denied
		}
		if a["tool"] == "test" {
			return tf.Test(ctx, p)
		}
		reports, err := scan.Run(ctx, p, a["tool"])
		return scan.Format(reports), err
	case "verify_fresh":
		k.Checked = k.Revision
		if !k.ask("Initialize and verify a temporary copy", "Downloads modules and runs provider code. Review the dependency sources first.\n"+k.SafeDiff()) {
			if k.Verdict != "Root validated" && k.Verdict != "Verification failed" {
				k.Verdict = "Verification declined"
			}
			return "", denied
		}
		return k.VerifyFresh(ctx)
	case "verify":
		k.Checked = k.Revision
		if !k.ask("Verify proposed Terraform", "Run fmt and validate on a temporary copy. Installed plugins may execute.") {
			if k.Verdict != "Root validated" && k.Verdict != "Verification failed" {
				k.Verdict = "Verification declined"
			}
			return "", denied
		}
		return k.Verify(ctx)
	case "docs", "schema", "draft":
		detail := a["provider"] + " " + a["kind"] + " " + a["name"]
		if name == "schema" || name == "draft" {
			if !k.ask("Inspect installed provider plugins", detail+" · terraform providers schema -json") {
				return "", denied
			}
			if name == "draft" {
				return tf.Draft(ctx, p, a["provider"], a["kind"], a["name"], a["label"])
			}
			return tf.Schema(ctx, p, a["provider"], a["kind"], a["name"])
		}
		if !k.ask("Fetch public provider documentation", detail+" "+a["version"]+" · raw.githubusercontent.com") {
			return "", denied
		}
		text, err := tf.Docs(ctx, p, a["provider"], a["kind"], a["name"], a["version"])
		if err != nil {
			return "", err
		}
		url, body, _ := strings.Cut(text, "\n")
		part, err := excerpt(body, a["anchor"])
		return url + "\n" + part, err
	case "cloud":
		if !k.ask("Read and share cloud CLI context with the model", a["provider"]+" · account, identity or project identifiers") {
			return "", denied
		}
		return Cloud(ctx, a["provider"])
	case "web_search":
		if !k.ask("Search the public web via Brave", a["query"]) {
			return "", denied
		}
		return Search(ctx, a["query"])
	case "shell", "run_tests":
		cmd := a["command"]
		if err := CheckCommand(cmd); err != nil {
			return "", err
		}
		action := "Run on host with your permissions · can change files and infrastructure"
		if name == "run_tests" {
			action = "Run on host in a temporary copy including pending code · full host permissions"
			cmdPreview := cmd + "\n\nPending changes:\n" + k.SafeDiff()
			if !k.ask(action, cmdPreview) {
				return "", denied
			}
		} else if !k.ask(action, cmd) {
			return "", denied
		}
		result, err := k.Command(ctx, cmd, name == "run_tests")
		status := "exit 0"
		if err != nil {
			status = err.Error()
		}
		output := Clean(tf.Redact(string(result)))
		if output != "" && !k.ask("Share this output with the model", output) {
			return status + " · output withheld", nil
		}
		return status + "\n" + output, nil
	}
	return "", errors.New("unknown tool")
}

func CheckCommand(cmd string) error {
	if strings.TrimSpace(cmd) == "" || len(cmd) > 4096 || Clean(cmd) != cmd {
		return errors.New("empty command, too long or contains control characters")
	}
	return nil
}

func (k *Kit) Command(ctx context.Context, cmd string, snapshot bool) ([]byte, error) {
	if err := CheckCommand(cmd); err != nil {
		return nil, err
	}
	run := func(dir string) ([]byte, error) {
		return runner.Run(ctx, dir, nil, 64<<10, "/bin/sh", "-c", cmd)
	}
	if snapshot {
		return k.Project.WithSources(run)
	}
	k.Checked = -1
	k.Verdict = "Workspace may have changed"
	return run(k.Project.Root.Name())
}

func safeSource(p *project.Project, path string) (string, error) {
	src, err := p.Read(path)
	if err != nil {
		return "", err
	}
	if project.Config(path) {
		for _, f := range tf.Analyze(path, src) {
			if f.Rule == "SEC01" {
				return "", errors.New("possible literal secret, remove it locally before reading")
			}
		}
	}
	return string(src), nil
}

func (k *Kit) SafeDiff() string {
	for name, c := range k.Project.Pending {
		if !project.Config(name) {
			continue
		}
		for _, f := range tf.Analyze(name, c.Before) {
			if f.Rule == "SEC01" {
				return "Diff withheld because a file may contain secrets."
			}
		}
	}
	return k.Project.Diff()
}

func (k *Kit) Edit(name string, a map[string]string) (string, error) {
	next := *k.Project
	next.Pending = maps.Clone(next.Pending)
	msg := "Staged in memory. Review using diff."
	if name == "rename_resource" {
		var err error
		msg, err = tf.RenameResource(&next, a["from"], a["new"])
		if err != nil {
			return "", err
		}
	} else {
		var c project.Change
		var err error
		if name == "create_resource" {
			c, err = tf.NewResource(&next, a["path"], a["type"], a["label"], a["attributes"])
		} else {
			c, err = next.Propose(a["path"], a["old"], a["new"])
		}
		if err != nil {
			return "", err
		}
		if bytes.Equal(c.Before, c.After) {
			delete(next.Pending, a["path"])
		} else {
			next.Pending[a["path"]] = c
		}
	}
	if next.Diff() == k.Project.Diff() {
		return "", errors.New("edit has no effect")
	}
	if !next.HasTerraformChanges() {
		k.Project.Pending = next.Pending
		k.Revision++
		k.Verdict = "Unverified changes"
		return msg, nil
	}
	var warnings []tf.Finding
	for _, path := range next.Names() {
		if !project.Config(path) {
			continue
		}
		c := next.Pending[path]
		for _, f := range tf.Analyze(path, c.After) {
			if f.Severity == "error" || f.Severity == "high" {
				return "", fmt.Errorf("proposal rejected, correct and retry: %s", f.String())
			}
			warnings = append(warnings, f)
		}
	}
	if _, fs, err := tf.Inspect(&next); err != nil {
		return "", err
	} else {
		for _, f := range fs {
			if f.Rule == "TF002" {
				return "", fmt.Errorf("duplicate declaration: %s", f.String())
			}
		}
	}
	impact, err := tf.Impact(&next)
	if err != nil {
		impact = err.Error()
	}
	k.Project.Pending = next.Pending
	k.Revision++
	k.Verdict = "Unverified changes"
	return msg + "\n" + Report(warnings) + "\n" + impact, nil
}

func (k *Kit) Verify(ctx context.Context) (string, error) {
	return k.record(tf.Validate(ctx, k.Project))
}
func (k *Kit) VerifyFresh(ctx context.Context) (string, error) {
	return k.record(tf.ValidateFresh(ctx, k.Project))
}
func (k *Kit) record(result string, err error) (string, error) {
	k.Checked = k.Revision
	if err != nil {
		k.Verdict = "Verification failed"
		return "", err
	}
	k.Verdict = "Root validated"
	return result, nil
}
