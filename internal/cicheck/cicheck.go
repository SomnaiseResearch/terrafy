// Package cicheck checks GitHub Actions workflows that run Terraform for
// the mistakes the Terraform guides warn about: long-lived cloud keys,
// actions that can change under a tag, applies of unreviewed code or of a
// plan nobody saw, and lock files CI does not enforce.
package cicheck

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Finding is one problem in a workflow.
type Finding struct {
	Line     int
	Severity string // high or medium
	ID       string
	Message  string
}

var (
	shaRE       = regexp.MustCompile(`^[0-9a-f]{40}$`)
	initRE      = regexp.MustCompile(`\b(terraform|tofu)\s+(-chdir=\S+\s+)?init\b[^\n]*`)
	applyRE     = regexp.MustCompile(`\b(terraform|tofu)\s+(-chdir=\S+\s+)?apply\b[^\n]*`)
	headRefRE   = regexp.MustCompile(`pull_request\.head\.(sha|ref)|github\.head_ref`)
	staticWith  = map[string]bool{"aws-access-key-id": true, "aws-secret-access-key": true, "creds": true, "credentials_json": true}
	staticEnv   = map[string]bool{"AWS_ACCESS_KEY_ID": true, "AWS_SECRET_ACCESS_KEY": true, "ARM_CLIENT_SECRET": true, "GOOGLE_CREDENTIALS": true}
	prTriggers  = map[string]bool{"pull_request": true, "pull_request_target": true}
	oidcAdvice  = "use OIDC instead: aws-actions/configure-aws-credentials with role-to-assume, azure/login with client-id and a federated credential, google-github-actions/auth with workload_identity_provider (each needs permissions: id-token: write)"
	shaAdvice   = "pin it to the full commit SHA of that release and keep the tag as a comment (uses: owner/action@<sha> # v4.1.0); a tag can be moved to other code"
	tokenAdvice = "set permissions at the top (contents: read, plus id-token: write for OIDC and pull-requests: write for plan comments)"
)

// Check reads a workflow file and returns its findings, sorted by line.
func Check(src []byte) ([]Finding, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil
	}
	root := doc.Content[0]
	var out []Finding
	add := func(line int, sev, id, msg string) {
		out = append(out, Finding{Line: line, Severity: sev, ID: id, Message: msg})
	}
	events := triggers(get(root, "on"))
	_, prTrigger := firstOf(events, prTriggers)
	topPerms := get(root, "permissions") != nil
	checkEnv(get(root, "env"), add)
	jobs := get(root, "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return out, nil
	}
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		name, job := jobs.Content[i], jobs.Content[i+1]
		if job.Kind != yaml.MappingNode {
			continue
		}
		if !topPerms && get(job, "permissions") == nil {
			add(name.Line, "medium", "TFY-CI-006", fmt.Sprintf("job %q has no permissions, so its token gets the repository's defaults, often write access; %s", name.Value, tokenAdvice))
		}
		checkEnv(get(job, "env"), add)
		steps := get(job, "steps")
		if steps == nil || steps.Kind != yaml.SequenceNode {
			continue
		}
		for _, step := range steps.Content {
			if step.Kind != yaml.MappingNode {
				continue
			}
			if uses := get(step, "uses"); uses != nil && uses.Kind == yaml.ScalarNode {
				checkUses(uses, step, events, add)
			}
			if with := get(step, "with"); with != nil && with.Kind == yaml.MappingNode {
				for j := 0; j+1 < len(with.Content); j += 2 {
					k, v := with.Content[j], with.Content[j+1]
					if staticWith[k.Value] && strings.Contains(v.Value, "secrets.") {
						add(k.Line, "high", "TFY-CI-002", fmt.Sprintf("%s passes long-lived cloud credentials from secrets; anyone who can change a workflow can use them; %s", k.Value, oidcAdvice))
					}
				}
			}
			checkEnv(get(step, "env"), add)
			if run := get(step, "run"); run != nil && run.Kind == yaml.ScalarNode {
				checkRun(run, prTrigger, add)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out, nil
}

func checkUses(uses, step *yaml.Node, events []string, add func(int, string, string, string)) {
	ref := uses.Value
	if strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "docker://") {
		return
	}
	at := strings.LastIndex(ref, "@")
	if at < 0 {
		add(uses.Line, "high", "TFY-CI-001", fmt.Sprintf("%s has no version, so it runs whatever its default branch has; %s", ref, shaAdvice))
		return
	}
	if !shaRE.MatchString(ref[at+1:]) {
		add(uses.Line, "high", "TFY-CI-001", fmt.Sprintf("%s follows %q, which can be moved to other code; %s", ref[:at], ref[at+1:], shaAdvice))
	}
	if strings.HasPrefix(ref, "actions/checkout@") && contains(events, "pull_request_target") {
		if with := get(step, "with"); with != nil {
			if r := get(with, "ref"); r != nil && headRefRE.MatchString(r.Value) {
				add(r.Line, "high", "TFY-CI-005", "pull_request_target runs with the repository's secrets, and this checks out the pull request's code: a fork can run anything with them; use pull_request for untrusted code, or check out only after a maintainer approved")
			}
		}
	}
}

func checkEnv(env *yaml.Node, add func(int, string, string, string)) {
	if env == nil || env.Kind != yaml.MappingNode {
		return
	}
	for j := 0; j+1 < len(env.Content); j += 2 {
		k, v := env.Content[j], env.Content[j+1]
		if staticEnv[k.Value] && strings.Contains(v.Value, "secrets.") {
			add(k.Line, "high", "TFY-CI-002", fmt.Sprintf("%s holds a long-lived cloud credential from secrets; %s", k.Value, oidcAdvice))
		}
	}
}

func checkRun(run *yaml.Node, prTrigger bool, add func(int, string, string, string)) {
	lines := strings.Split(run.Value, "\n")
	for i, line := range lines {
		// A literal block starts on the line after "run: |".
		at := run.Line + i
		if run.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			at = run.Line + 1 + i
		}
		if m := initRE.FindString(line); m != "" && !strings.Contains(m, "-lockfile=readonly") {
			add(at, "medium", "TFY-CI-003", "init without -lockfile=readonly can install providers the lock file does not name and change it in CI; add -lockfile=readonly so CI uses exactly the reviewed versions")
		}
		m := applyRE.FindString(line)
		if m == "" {
			continue
		}
		if prTrigger {
			add(at, "high", "TFY-CI-004", "this workflow runs on pull requests and applies: the code of an unmerged, unreviewed change reaches real infrastructure; plan on pull requests and apply after the merge, behind an environment with required reviewers")
			continue
		}
		if !appliesPlanFile(m) {
			add(at, "medium", "TFY-CI-007", "apply without a plan file plans again and applies at once, so what runs is not the plan anyone reviewed; save the plan (plan -out=tfplan), review it, then apply that file")
		}
	}
}

// appliesPlanFile reports whether an apply command names a plan file: a
// word after "apply" that is not a flag.
func appliesPlanFile(cmd string) bool {
	fields := strings.Fields(cmd)
	seen := false
	for _, f := range fields {
		if f == "apply" {
			seen = true
			continue
		}
		if seen && !strings.HasPrefix(f, "-") && !strings.ContainsAny(f, "|&;>") {
			return true
		}
	}
	return false
}

func triggers(on *yaml.Node) []string {
	if on == nil {
		return nil
	}
	switch on.Kind {
	case yaml.ScalarNode:
		return []string{on.Value}
	case yaml.SequenceNode:
		var out []string
		for _, n := range on.Content {
			out = append(out, n.Value)
		}
		return out
	case yaml.MappingNode:
		var out []string
		for i := 0; i < len(on.Content); i += 2 {
			out = append(out, on.Content[i].Value)
		}
		return out
	}
	return nil
}

func get(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func firstOf(xs []string, set map[string]bool) (string, bool) {
	for _, x := range xs {
		if set[x] {
			return x, true
		}
	}
	return "", false
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
