// Package secrets detects and redacts credentials in text before it reaches
// a model, and finds hardcoded secrets in Terraform files.
package secrets

import (
	"regexp"
	"strings"
)

// Pattern is a named secret pattern.
type Pattern struct {
	Name string
	re   *regexp.Regexp
	// group is the submatch that holds the secret; 0 means the whole match.
	group int
}

var patterns = []Pattern{
	{Name: "private key", re: regexp.MustCompile(`-----BEGIN (?:RSA |EC |DSA |OPENSSH |PGP |ENCRYPTED )?PRIVATE KEY(?: BLOCK)?-----[\s\S]*?-----END (?:RSA |EC |DSA |OPENSSH |PGP |ENCRYPTED )?PRIVATE KEY(?: BLOCK)?-----`)},
	{Name: "AWS access key id", re: regexp.MustCompile(`\b((?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16})\b`), group: 1},
	{Name: "AWS secret access key", re: regexp.MustCompile(`(?i)(?:aws_?secret_?access_?key|secret_?key)["'\s]*[:=]\s*["']?([A-Za-z0-9/+=]{40})\b`), group: 1},
	{Name: "Anthropic API key", re: regexp.MustCompile(`\b(sk-ant-[A-Za-z0-9_\-]{20,})`), group: 1},
	{Name: "OpenAI style API key", re: regexp.MustCompile(`\b(sk-(?:proj-|svcacct-)?[A-Za-z0-9_\-]{20,})`), group: 1},
	{Name: "GitHub token", re: regexp.MustCompile(`\b((?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,})`), group: 1},
	{Name: "Slack token", re: regexp.MustCompile(`\b(xox[abposr]-[A-Za-z0-9-]{10,})`), group: 1},
	{Name: "Google API key", re: regexp.MustCompile(`\b(AIza[0-9A-Za-z_\-]{35})`), group: 1},
	{Name: "Azure storage key", re: regexp.MustCompile(`(?i)AccountKey=([A-Za-z0-9+/=]{60,})`), group: 1},
	{Name: "Azure client secret", re: regexp.MustCompile(`(?i)(?:client_?secret|ARM_CLIENT_SECRET)["'\s]*[:=]\s*["']?([A-Za-z0-9~._\-]{34,})`), group: 1},
	{Name: "Terraform Cloud token", re: regexp.MustCompile(`\b([A-Za-z0-9]{14}\.atlasv1\.[A-Za-z0-9_\-]{60,})`), group: 1},
	{Name: "HashiCorp Vault token", re: regexp.MustCompile(`\b(hvs\.[A-Za-z0-9_\-]{24,})`), group: 1},
	{Name: "Stripe key", re: regexp.MustCompile(`\b((?:sk|rk)_live_[A-Za-z0-9]{20,})`), group: 1},
	{Name: "JSON web token", re: regexp.MustCompile(`\b(eyJ[A-Za-z0-9_\-]{10,}\.eyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,})`), group: 1},
	{Name: "password assignment", re: regexp.MustCompile(`(?i)\b(?:password|passwd|admin_password|master_password|db_password)\s*=\s*"([^"$\{]{6,})"`), group: 1},
}

// Finding is a detected secret.
type Finding struct {
	Name string
	Line int
}

// Redact replaces secrets with a placeholder.
func Redact(s string) string {
	if s == "" {
		return s
	}
	for _, p := range patterns {
		if p.group == 0 {
			s = p.re.ReplaceAllString(s, "[REDACTED "+p.Name+"]")
			continue
		}
		s = p.re.ReplaceAllStringFunc(s, func(m string) string {
			sub := p.re.FindStringSubmatch(m)
			if len(sub) <= p.group || sub[p.group] == "" {
				return m
			}
			return strings.Replace(m, sub[p.group], "[REDACTED "+p.Name+"]", 1)
		})
	}
	return s
}

// Scan finds secrets in text and reports their line numbers.
func Scan(s string) []Finding {
	var out []Finding
	for _, p := range patterns {
		for _, loc := range p.re.FindAllStringIndex(s, -1) {
			out = append(out, Finding{Name: p.Name, Line: strings.Count(s[:loc[0]], "\n") + 1})
		}
	}
	return out
}
