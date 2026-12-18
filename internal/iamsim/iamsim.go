// Package iamsim answers "may this role do that?" from a module's code,
// without AWS. It collects the policies the configuration gives a role or
// user (inline, attached, through groups, the permissions boundary) and
// the resource policies on the target, and evaluates them as IAM does: an
// explicit deny wins, then an allow from the identity policies that the
// boundary also allows, or from a resource policy that names the
// principal. Values only apply knows (a key id, a generated name) stay
// holes such as {{aws_kms_key.data.key_id}}: a policy that refers to the
// same object still matches exactly, and a literal pattern that might
// match makes the answer "unknown" instead of a guess.
package iamsim

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Statement is one statement of a policy.
type Statement struct {
	Effect       string
	Actions      []string
	NotActions   []string
	Resources    []string
	NotResources []string
	// Principals are the principals of a resource or trust policy
	// statement as type:value (AWS:arn:aws:iam::123456789012:root,
	// Service:lambda.amazonaws.com) or "*"; empty in identity policies.
	Principals []string
	// NotPrincipals are the principals a NotPrincipal element leaves out,
	// in the same form: the statement applies to every other principal.
	NotPrincipals []string
	// Conditions name the condition operators and keys, which the
	// simulation cannot check offline, with their values in CondValues
	// (by operator and lower-case key: "ArnLike aws:sourcearn").
	Conditions []string
	CondValues map[string][]string
	// Source names where it comes from: aws_iam_role_policy.app, statement 1.
	Source string
}

// ParseJSON reads the statements of an IAM policy document.
func ParseJSON(doc, source string) ([]Statement, error) {
	var d struct {
		Statement any `json:"Statement"`
	}
	if err := json.Unmarshal([]byte(doc), &d); err != nil {
		return nil, fmt.Errorf("%s: not a policy document: %w", source, err)
	}
	var raw []map[string]any
	switch t := d.Statement.(type) {
	case []any:
		for _, s := range t {
			if m, ok := s.(map[string]any); ok {
				raw = append(raw, m)
			}
		}
	case map[string]any:
		raw = append(raw, t)
	}
	var out []Statement
	for i, s := range raw {
		st := Statement{
			Effect:       str(s["Effect"]),
			Actions:      strs(s["Action"]),
			NotActions:   strs(s["NotAction"]),
			Resources:    strs(s["Resource"]),
			NotResources: strs(s["NotResource"]),
			Source:       fmt.Sprintf("%s, statement %d", source, i+1),
		}
		if sid := str(s["Sid"]); sid != "" {
			st.Source = fmt.Sprintf("%s, statement %q", source, sid)
		}
		st.Principals = principalList(s["Principal"])
		st.NotPrincipals = principalList(s["NotPrincipal"])
		if c, ok := s["Condition"].(map[string]any); ok {
			st.CondValues = map[string][]string{}
			for op, block := range c {
				if m, ok := block.(map[string]any); ok {
					for k, v := range m {
						st.Conditions = append(st.Conditions, op+" "+k)
						st.CondValues[op+" "+strings.ToLower(k)] = strs(v)
					}
				}
			}
			sort.Strings(st.Conditions)
		}
		out = append(out, st)
	}
	return out, nil
}

// principalList reads a Principal or NotPrincipal element as type:value
// entries, with "*" for anyone.
func principalList(v any) []string {
	var out []string
	switch p := v.(type) {
	case string:
		out = []string{p}
	case map[string]any:
		for typ, v := range p {
			for _, id := range strs(v) {
				if typ == "AWS" && id == "*" {
					out = append(out, "*")
					continue
				}
				out = append(out, typ+":"+id)
			}
		}
		sort.Strings(out)
	}
	return out
}

// principalMatch says whether a statement of a resource or trust policy
// applies to a principal; match compares one type:value entry with it. A
// statement with NotPrincipal applies to every principal it does not
// list. A listed entry leaves the principal out for sure only when exact
// is set: IAM matches a role's requests by its session, the role and its
// account, which the simulation does not model.
func principalMatch(s Statement, exact bool, match func(string) outcome) outcome {
	if len(s.NotPrincipals) == 0 {
		best := oNo
		for _, pr := range s.Principals {
			if pr == "*" {
				return oYes
			}
			best = or(best, match(pr))
		}
		return best
	}
	listed := oNo
	for _, pr := range s.NotPrincipals {
		if pr == "*" {
			return oNo
		}
		listed = or(listed, match(pr))
	}
	switch {
	case listed == oNo:
		return oYes
	case listed == oYes && exact:
		return oNo
	}
	return oMaybe
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func strs(v any) []string {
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

// Principal is an IAM role or user with the policies that apply to it.
type Principal struct {
	Address string `json:"address"`
	Kind    string `json:"kind"` // role or user
	ARN     string `json:"arn"`
	Name    string `json:"name"`
	File    string `json:"file"`
	// Account is the account the principal lives in.
	Account  string      `json:"-"`
	Identity []Statement `json:"-"`
	// Boundary is the permissions boundary, when HasBoundary.
	Boundary    []Statement `json:"-"`
	HasBoundary bool        `json:"-"`
	// BoundaryUnknown is set when the boundary policy is not known.
	BoundaryUnknown bool `json:"-"`
	// Trust is the role's trust policy; TrustUnknown is set when it is
	// not known statically.
	Trust        []Statement `json:"-"`
	TrustUnknown bool        `json:"-"`
	// Unknown names the policies that could not be read: their
	// statements are missing from the simulation.
	Unknown []string `json:"unknown,omitempty"`
}

// Target is what an action is done on.
type Target struct {
	// Address names the object in the configuration, when there is one.
	Address string
	ARN     string
	// Policies are the statements of the resource policies on it.
	Policies []Statement
	// KMS is set for a KMS key: its key policy must allow the principal,
	// or allow the account and so let IAM policies decide.
	KMS bool
	// KeyPolicy is set when the configuration writes the key policy; a
	// key without one gets the default, which lets IAM policies decide.
	KeyPolicy bool
	// PolicyUnknown is set when a resource policy on it is not known
	// statically: it may grant or deny more.
	PolicyUnknown bool
}

// Decision is the answer for one action on one target.
type Decision struct {
	Principal string `json:"principal"`
	Action    string `json:"action"`
	Resource  string `json:"resource"`
	// Verdict is allowed, denied (nothing allows it), explicit-deny,
	// conditional (allowed only if conditions hold, or only if the
	// conditions of a deny do not; the notes name that deny) or unknown
	// (a value only apply knows, or a policy not known offline, decides).
	Verdict string `json:"verdict"`
	// By name the statements that decide it.
	By []string `json:"by,omitempty"`
	// Conditions are the conditions an allowing statement needs.
	Conditions []string `json:"conditions,omitempty"`
	// Notes explain an unknown or denied verdict.
	Notes []string `json:"notes,omitempty"`
}

// outcome is what a set of statements says about a request.
type outcome int

const (
	oNo outcome = iota
	oMaybe
	oCond
	oYes
)

func and(a, b outcome) outcome {
	if a == oNo || b == oNo {
		return oNo
	}
	if a == oMaybe || b == oMaybe {
		return oMaybe
	}
	if a == oCond || b == oCond {
		return oCond
	}
	return oYes
}

func or(a, b outcome) outcome {
	if a > b {
		return a
	}
	return b
}

func minOutcome(a, b outcome) outcome {
	if a < b {
		return a
	}
	return b
}

// scan is what the allow statements of a list say, with the statements
// that say it.
type scan struct {
	o     outcome
	by    []string
	conds []string
}

// allows scans the allow statements of a list for the action on the
// target. principal, when set, must be named by each statement.
func allows(list []Statement, action, arn string, principal func(Statement, bool) outcome) scan {
	var sc scan
	var conds []string
	for _, s := range list {
		if !strings.EqualFold(s.Effect, "Allow") || !actionMatches(s, action) {
			continue
		}
		o := resourceMatches(s, arn)
		if principal != nil {
			o = minOutcome(o, principal(s, false))
		}
		if o == oNo {
			continue
		}
		if o == oYes && len(s.Conditions) > 0 {
			o = oCond
			conds = append(conds, s.Conditions...)
		}
		switch {
		case o > sc.o:
			sc.o, sc.by = o, []string{s.Source}
		case o == sc.o:
			sc.by = append(sc.by, s.Source)
		}
	}
	if sc.o == oCond {
		sc.conds = conds
	}
	return sc
}

// Evaluate decides whether the principal may do the action on the target.
func Evaluate(p *Principal, action string, t Target) Decision {
	d := Decision{Principal: p.Address, Action: action, Resource: t.ARN}
	if t.Address != "" {
		d.Resource = t.Address
	}
	named := func(s Statement, deny bool) outcome { return names(s, p, deny) }
	// An explicit deny anywhere wins. A deny with conditions applies only
	// to some requests, which the simulation cannot tell offline.
	var maybeDeny []string
	condDeny := false
	for _, group := range []struct {
		list      []Statement
		principal func(Statement, bool) outcome
	}{{p.Identity, nil}, {p.Boundary, nil}, {t.Policies, named}} {
		for _, s := range group.list {
			if !strings.EqualFold(s.Effect, "Deny") || !actionMatches(s, action) {
				continue
			}
			o := resourceMatches(s, t.ARN)
			if group.principal != nil {
				o = minOutcome(o, group.principal(s, true))
			}
			switch {
			case o == oYes && len(s.Conditions) == 0:
				d.Verdict, d.By = "explicit-deny", []string{s.Source}
				return d
			case o == oYes:
				condDeny = true
				d.Notes = append(d.Notes, fmt.Sprintf("%s denies it when %s", s.Source, strings.Join(s.Conditions, ", ")))
			case o == oMaybe:
				maybeDeny = append(maybeDeny, s.Source)
			}
		}
	}
	id := allows(p.Identity, action, t.ARN, nil)
	identity := id.o
	if len(p.Unknown) > 0 && identity < oMaybe {
		// A policy not known offline may allow it.
		identity = oMaybe
	}
	var boundary scan
	if p.HasBoundary {
		boundary = allows(p.Boundary, action, t.ARN, nil)
		if p.BoundaryUnknown && boundary.o < oMaybe {
			boundary.o = oMaybe
		}
		identity = and(identity, boundary.o)
	}
	res := allows(t.Policies, action, t.ARN, named)
	if t.PolicyUnknown && res.o < oMaybe {
		res.o = oMaybe
	}
	var allow outcome
	if t.KMS {
		// The key policy must allow the principal itself, or the account,
		// which lets the identity policies decide.
		root := oYes
		if t.KeyPolicy {
			root = allows(t.Policies, action, t.ARN, func(s Statement, _ bool) outcome { return namesAccount(s, p.Account) }).o
			if t.PolicyUnknown && root < oMaybe {
				root = oMaybe
			}
		}
		identity = and(root, identity)
		if root == oNo && id.o >= oMaybe {
			d.Notes = append(d.Notes, "the key policy neither allows the principal nor lets IAM policies decide (no statement for the account root), so the identity policy alone does not grant it")
		}
	}
	allow = or(res.o, identity)
	if p.HasBoundary && boundary.o < oYes && id.o >= oCond {
		switch boundary.o {
		case oNo:
			d.Notes = append(d.Notes, "the identity policies allow it, but the permissions boundary does not")
		case oMaybe:
			d.Notes = append(d.Notes, "the permissions boundary decides, and it is not fully known")
		}
	}
	if p.HasBoundary && res.o >= oCond && boundary.o < oYes && identity < oCond {
		// Whether a boundary limits a grant from a resource policy depends
		// on whether the policy names the role or a session of it.
		allow = minOutcome(allow, oMaybe)
		d.Notes = append(d.Notes, "a resource policy grants it, but the permissions boundary does not; whether the boundary limits that grant depends on the principal the policy names")
	}
	granted := allow
	if len(maybeDeny) > 0 && allow >= oCond {
		allow = oMaybe
		d.Notes = append(d.Notes, "a deny may apply: "+strings.Join(maybeDeny, "; "))
	}
	if condDeny && allow == oYes {
		allow = oCond
	}
	if t.PolicyUnknown {
		d.Notes = append(d.Notes, "a resource policy on "+d.Resource+" is not known statically; it is not checked")
	}
	collect := func(o outcome) []string {
		var by []string
		if res.o == o {
			by = append(by, res.by...)
		}
		if identity == o {
			by = append(by, id.by...)
		}
		return by
	}
	// The statements that grant it, also when a deny that may apply
	// lowered the verdict.
	switch allow {
	case oYes:
		d.Verdict = "allowed"
		d.By = collect(granted)
	case oCond:
		d.Verdict = "conditional"
		d.By = collect(granted)
		d.Conditions = dedupe(append(append([]string{}, id.conds...), res.conds...))
	case oMaybe:
		d.Verdict = "unknown"
		d.By = collect(granted)
	default:
		d.Verdict = "denied"
	}
	if allow == oMaybe && len(p.Unknown) > 0 {
		d.Notes = append(d.Notes, "not known offline: "+strings.Join(p.Unknown, "; "))
	}
	d.By = dedupe(d.By)
	return d
}

// names says whether a resource policy statement names the principal. An
// allow counts only for the principal itself or anyone; a deny also for
// its account, which covers everyone in it.
//
// A NotPrincipal list leaves the principal out when it names the
// principal or its account; whether that covers the role's session is
// not modeled, so the answer is a maybe then.
func names(s Statement, p *Principal, deny bool) outcome {
	account := func(v string) outcome {
		return or(sameValue(v, p.Account), sameValue(v, "arn:aws:iam::"+p.Account+":root"))
	}
	if len(s.NotPrincipals) > 0 {
		return principalMatch(s, false, func(pr string) outcome {
			v, ok := strings.CutPrefix(pr, "AWS:")
			if !ok {
				return oNo
			}
			return or(sameValue(v, p.ARN), account(v))
		})
	}
	return principalMatch(s, false, func(pr string) outcome {
		v, ok := strings.CutPrefix(pr, "AWS:")
		if !ok {
			return oNo
		}
		if deny {
			return or(sameValue(v, p.ARN), account(v))
		}
		return sameValue(v, p.ARN)
	})
}

// namesAccount says whether a statement names the account root.
func namesAccount(s Statement, account string) outcome {
	best := oNo
	for _, pr := range s.Principals {
		if pr == "*" {
			return oYes
		}
		if v, ok := strings.CutPrefix(pr, "AWS:"); ok {
			best = or(best, sameValue(v, account))
			best = or(best, sameValue(v, "arn:aws:iam::"+account+":root"))
		}
	}
	return best
}

// Trusts says whether a role's trust policy lets a service, such as
// lambda.amazonaws.com, assume it: allowed, conditional, unknown or
// denied.
func Trusts(p *Principal, service string) string {
	named := func(s Statement, _ bool) outcome { return principalMatch(s, true, serviceEntry(service)) }
	sc := allows(p.Trust, "sts:AssumeRole", p.ARN, named)
	for _, s := range p.Trust {
		if !strings.EqualFold(s.Effect, "Deny") || !actionMatches(s, "sts:AssumeRole") || named(s, true) != oYes {
			continue
		}
		if len(s.Conditions) == 0 {
			return "denied"
		}
		// A deny with conditions may apply to the service.
		sc.o = minOutcome(sc.o, oCond)
	}
	if p.TrustUnknown && sc.o < oMaybe {
		sc.o = oMaybe
	}
	return map[outcome]string{oYes: "allowed", oCond: "conditional", oMaybe: "unknown", oNo: "denied"}[sc.o]
}

// serviceEntry compares a principal entry with an AWS service principal
// such as lambda.amazonaws.com.
func serviceEntry(service string) func(string) outcome {
	return func(pr string) outcome {
		switch {
		case pr == "Service:"+service:
			return oYes
		case strings.HasPrefix(pr, "Service:") && HasHole(pr):
			return oMaybe
		}
		return oNo
	}
}

// sameValue compares two exact values (principals take no wildcards),
// either of which may have holes.
func sameValue(a, b string) outcome {
	if a == b {
		return oYes
	}
	if (HasHole(a) || HasHole(b)) && globsIntersect(holesToStar(a), holesToStar(b)) {
		return oMaybe
	}
	return oNo
}

func dedupe(list []string) []string {
	sort.Strings(list)
	var out []string
	for i, s := range list {
		if i == 0 || s != list[i-1] {
			out = append(out, s)
		}
	}
	return out
}

// actionMatches says whether a statement covers an action.
func actionMatches(s Statement, action string) bool {
	a := strings.ToLower(action)
	if len(s.NotActions) > 0 {
		for _, p := range s.NotActions {
			if wildMatch(strings.ToLower(p), a) {
				return false
			}
		}
		return true
	}
	for _, p := range s.Actions {
		if wildMatch(strings.ToLower(p), a) {
			return true
		}
	}
	return false
}

func resourceMatches(s Statement, arn string) outcome {
	if len(s.Resources) == 0 && len(s.NotResources) == 0 {
		// A trust policy names no resource: it is the role itself.
		return oYes
	}
	if len(s.NotResources) > 0 {
		best := oYes
		for _, r := range s.NotResources {
			switch matchARN(r, arn) {
			case oYes:
				return oNo
			case oMaybe:
				best = oMaybe
			}
		}
		return best
	}
	best := oNo
	for _, r := range s.Resources {
		best = or(best, matchARN(r, arn))
	}
	return best
}

// matchARN matches a resource pattern against an ARN. Holes in either,
// and IAM policy variables such as ${aws:username} in the pattern, make a
// match that depends on their value a maybe.
func matchARN(pattern, arn string) outcome {
	if pattern == "*" || wildMatch(pattern, arn) {
		return oYes
	}
	vars := policyVarRE.MatchString(pattern)
	if !vars && !HasHole(pattern) && !HasHole(arn) {
		return oNo
	}
	if globsIntersect(policyVarRE.ReplaceAllString(holesToStar(pattern), "*"), holesToStar(arn)) {
		return oMaybe
	}
	return oNo
}

// policyVarRE finds IAM policy variables, which AWS fills in for each
// request.
var policyVarRE = regexp.MustCompile(`\$\{[^{}]*\}`)

// Holes stand for values only apply knows.
const (
	holeOpen  = "{{"
	holeClose = "}}"
)

func hole(what string) string { return holeOpen + what + holeClose }

var holeRE = regexp.MustCompile(`\{\{[^{}]*\}\}`)

// HasHole says whether a value has parts only apply knows.
func HasHole(s string) bool { return strings.Contains(s, holeOpen) }

// holesToStar turns holes into wildcards: an account id is twelve
// characters, anything else any number.
func holesToStar(s string) string {
	return holeRE.ReplaceAllStringFunc(s, func(h string) string {
		if h == hole("account") {
			return "????????????"
		}
		return "*"
	})
}

// wildMatch matches IAM wildcards: * for any characters, ? for one.
func wildMatch(p, s string) bool {
	pi, si, star, mark := 0, 0, -1, 0
	for si < len(s) {
		switch {
		case pi < len(p) && (p[pi] == '?' || p[pi] == s[si]):
			pi++
			si++
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, si
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// globsIntersect says whether some string matches both patterns.
func globsIntersect(p, q string) bool {
	seen := map[[2]int]bool{}
	var rec func(i, j int) bool
	rec = func(i, j int) bool {
		key := [2]int{i, j}
		if v, ok := seen[key]; ok {
			return v
		}
		seen[key] = false
		var r bool
		switch {
		case i == len(p) && j == len(q):
			r = true
		case i < len(p) && p[i] == '*':
			r = rec(i+1, j) || (j < len(q) && rec(i, j+1))
		case j < len(q) && q[j] == '*':
			r = rec(i, j+1) || (i < len(p) && rec(i+1, j))
		case i < len(p) && j < len(q) && (p[i] == '?' || q[j] == '?' || p[i] == q[j]):
			r = rec(i+1, j+1)
		}
		seen[key] = r
		return r
	}
	return rec(0, 0)
}

// BoundaryBlocks says whether a known permissions boundary leaves none of
// the actions an action pattern covers (s3:*, *).
func BoundaryBlocks(p *Principal, pattern string) bool {
	if !p.HasBoundary || p.BoundaryUnknown {
		return false
	}
	return allows(p.Boundary, strings.ReplaceAll(pattern, "*", "x"), "*", nil).o == oNo
}
