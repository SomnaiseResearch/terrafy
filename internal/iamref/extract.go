package iamref

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
)

// Use is one IAM action written in the configuration.
type Use struct {
	Action  string
	Address string
	File    string
	Line    int
}

// Actions returns the IAM actions the configuration writes: the actions of
// aws_iam_policy_document statements, and Action and NotAction in JSON
// policies, whether the policy is a known string or the source of a
// jsonencode() that refers to other resources.
func Actions(in *policy.Input) []Use {
	var out []Use
	add := func(r policy.Resource, actions []string) {
		for _, a := range actions {
			out = append(out, Use{Action: a, Address: r.Address, File: r.File, Line: r.Line})
		}
	}
	for _, r := range in.Resources {
		if !strings.HasPrefix(r.Type, "aws_") {
			continue
		}
		if r.Mode == "data" && r.Type == "aws_iam_policy_document" {
			for _, st := range asList(r.Values["statement"]) {
				m, _ := st.(map[string]any)
				for _, key := range []string{"actions", "not_actions"} {
					add(r, strings_(m[key]))
				}
			}
			continue
		}
		walkPolicies(r.Values, "", func(text string) { add(r, jsonActions(text)) })
		keys := make([]string, 0, len(r.Source))
		for k := range r.Source {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if isPolicyKey(k) {
				add(r, sourceActions(r.Source[k]))
			}
		}
	}
	return out
}

func isPolicyKey(key string) bool {
	if i := strings.LastIndex(key, "."); i >= 0 {
		key = key[i+1:]
	}
	return key == "policy" || strings.HasSuffix(key, "_policy")
}

// walkPolicies calls fn with every known string value under a policy key.
func walkPolicies(v any, key string, fn func(string)) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			walkPolicies(x, k, fn)
		}
	case []any:
		for _, x := range t {
			walkPolicies(x, key, fn)
		}
	case string:
		if isPolicyKey(key) && strings.Contains(t, "Statement") {
			fn(t)
		}
	}
}

// jsonActions returns Action and NotAction of a JSON policy document.
func jsonActions(text string) []string {
	var doc struct {
		Statement json.RawMessage `json:"Statement"`
	}
	if json.Unmarshal([]byte(text), &doc) != nil || len(doc.Statement) == 0 {
		return nil
	}
	var sts []map[string]any
	if json.Unmarshal(doc.Statement, &sts) != nil {
		var one map[string]any
		if json.Unmarshal(doc.Statement, &one) != nil {
			return nil
		}
		sts = []map[string]any{one}
	}
	var out []string
	for _, st := range sts {
		for _, key := range []string{"Action", "NotAction"} {
			out = append(out, strings_(st[key])...)
		}
	}
	return out
}

// actionListRE finds Action = [...] or "Action": "..." in HCL or JSON
// source. Case-sensitive, and the key must start a line or follow {, a
// comma or a bracket, so default_action and condition keys such as
// "aws:ResourceTag/Action" do not match.
var actionListRE = regexp.MustCompile(`(?s)(?:^|[\s{,(\[])"?(?:Not)?Action"?\s*[=:]\s*(\[[^\]]*\]|"[^"]*")`)
var quotedRE = regexp.MustCompile(`"([^"]*)"`)

// commentLineRE matches whole HCL comment lines, which may mention actions
// that are not part of the policy.
var commentLineRE = regexp.MustCompile(`(?m)^\s*(#|//).*$`)

// sourceActions returns the literal actions in policy source text.
func sourceActions(src string) []string {
	src = commentLineRE.ReplaceAllString(src, "")
	var out []string
	for _, m := range actionListRE.FindAllStringSubmatch(src, -1) {
		for _, q := range quotedRE.FindAllStringSubmatch(m[1], -1) {
			out = append(out, q[1])
		}
	}
	return out
}

func asList(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case map[string]any:
		return []any{t}
	}
	return nil
}

func strings_(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case []any:
		var out []string
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
