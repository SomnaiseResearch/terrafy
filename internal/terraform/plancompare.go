package terraform

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"
)

// PlanDelta is how one object's planned change differs between two plans.
type PlanDelta struct {
	Address string `json:"address"`
	// Before and After are the actions in the first and the second plan:
	// create, update, a replacement in either order (replaceDestroyFirst,
	// replaceCreateFirst), delete, read, forget, or none.
	Before string `json:"before"`
	After  string `json:"after"`
	// Attrs are the attributes whose planned value differs.
	Attrs []AttrDelta `json:"attrs,omitempty"`
	// ReplaceBefore and ReplaceAfter are the attributes that force the
	// replacement in each plan.
	ReplaceBefore []string `json:"replace_before,omitempty"`
	ReplaceAfter  []string `json:"replace_after,omitempty"`
}

// AttrDelta is one attribute's planned value in two plans; secrets are
// masked and values only apply knows say so.
type AttrDelta struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// ComparePlans lists the objects whose planned change differs between two
// plans: another action, other attributes forcing a replacement, or other
// planned values. Objects that change the same way in both are left out.
func ComparePlans(a, b *tfjson.Plan) []PlanDelta {
	before, after := changesByAddress(a), changesByAddress(b)
	addrs := map[string]bool{}
	for k := range before {
		addrs[k] = true
	}
	for k := range after {
		addrs[k] = true
	}
	var out []PlanDelta
	for addr := range addrs {
		x, y := before[addr], after[addr]
		d := PlanDelta{Address: addr, Before: actionName(x), After: actionName(y), ReplaceBefore: replacePaths(x), ReplaceAfter: replacePaths(y)}
		if d.Before == "none" && d.After == "none" {
			continue
		}
		if d.Before == d.After {
			switch d.After {
			case "create", "update", replaceDestroyFirst, replaceCreateFirst:
				d.Attrs = attrDeltas(x, y)
			}
			if len(d.Attrs) == 0 && strings.Join(d.ReplaceBefore, ",") == strings.Join(d.ReplaceAfter, ",") {
				continue
			}
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

func changesByAddress(p *tfjson.Plan) map[string]*tfjson.ResourceChange {
	out := map[string]*tfjson.ResourceChange{}
	if p == nil {
		return out
	}
	for _, rc := range p.ResourceChanges {
		if rc != nil && rc.Change != nil {
			out[rc.Address] = rc
		}
	}
	return out
}

// The two orders of a replacement: the default, and the one of
// create_before_destroy.
const (
	replaceDestroyFirst = "replace (destroy before create)"
	replaceCreateFirst  = "replace (create before destroy)"
)

func actionName(rc *tfjson.ResourceChange) string {
	if rc == nil || rc.Change == nil {
		return "none"
	}
	a := rc.Change.Actions
	switch {
	case a.DestroyBeforeCreate():
		return replaceDestroyFirst
	case a.CreateBeforeDestroy():
		return replaceCreateFirst
	case a.Create():
		return "create"
	case a.Update():
		return "update"
	case a.Delete():
		return "delete"
	case a.Read():
		return "read"
	case len(a) == 1 && a[0] == tfjson.ActionForget:
		return "forget"
	}
	return "none"
}

func replacePaths(rc *tfjson.ResourceChange) []string {
	if rc == nil || rc.Change == nil {
		return nil
	}
	var out []string
	for _, p := range rc.Change.ReplacePaths {
		out = append(out, pathString(p))
	}
	sort.Strings(out)
	return out
}

// sensitiveMark starts the digest of a secret value in flattened values.
const sensitiveMark = "\x00sensitive:"

// maxAttrDeltas is how many differing attributes one object lists.
const maxAttrDeltas = 8

func attrDeltas(x, y *tfjson.ResourceChange) []AttrDelta {
	a, b := map[string]string{}, map[string]string{}
	flattenPlanned("", x.Change.After, x.Change.AfterUnknown, x.Change.AfterSensitive, false, a)
	flattenPlanned("", y.Change.After, y.Change.AfterUnknown, y.Change.AfterSensitive, false, b)
	paths := map[string]bool{}
	for k := range a {
		paths[k] = true
	}
	for k := range b {
		paths[k] = true
	}
	var out []AttrDelta
	for p := range paths {
		va, oka := a[p]
		vb, okb := b[p]
		if va == vb {
			continue
		}
		// Values are compared in full; only what is shown is shortened.
		plainA := oka && !strings.HasPrefix(va, sensitiveMark)
		plainB := okb && !strings.HasPrefix(vb, sensitiveMark)
		switch {
		case plainA && plainB:
			va, vb = previews(va, vb)
		case plainA:
			va = clip([]rune(va), 0)
		case plainB:
			vb = clip([]rune(vb), 0)
		}
		if !oka {
			va = "(not set)"
		}
		if !okb {
			vb = "(not set)"
		}
		if strings.HasPrefix(va, sensitiveMark) {
			va = "(sensitive)"
		}
		if strings.HasPrefix(vb, sensitiveMark) {
			vb = "(sensitive, another value)"
			if va != "(sensitive)" {
				vb = "(sensitive)"
			}
		}
		out = append(out, AttrDelta{Path: p, Before: va, After: vb})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	if len(out) > maxAttrDeltas {
		out = append(out[:maxAttrDeltas], AttrDelta{Path: fmt.Sprintf("and %d more", len(out)-maxAttrDeltas)})
	}
	return out
}

// flattenPlanned renders planned values by path, in full: secrets
// (marked sensitive by the plan, or named like one) masked, unknown
// values as known after apply.
func flattenPlanned(path string, v, unknown, sensitive any, secret bool, out map[string]string) {
	if sensitive == true || secret {
		// A digest tells another secret value apart; it is never shown.
		data, _ := json.Marshal(v)
		sum := sha256.Sum256(data)
		out[path] = sensitiveMark + hex.EncodeToString(sum[:8])
		return
	}
	if unknown == true {
		out[path] = "(known after apply)"
		return
	}
	child := func(key string, i int, vv any) (any, any) {
		pick := func(container any) any {
			switch c := container.(type) {
			case map[string]any:
				return c[key]
			case []any:
				if i >= 0 && i < len(c) {
					return c[i]
				}
			}
			return nil
		}
		return pick(unknown), pick(sensitive)
	}
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			if unknownChildren(unknown) {
				out[path] = "(known after apply)"
			}
			return
		}
		for k, e := range t {
			u, s := child(k, -1, e)
			p := k
			if path != "" {
				p = path + "." + k
			}
			flattenPlanned(p, e, u, s, secretName(k), out)
		}
		// Attributes only known after apply are missing from the values.
		if m, ok := unknown.(map[string]any); ok {
			for k, u := range m {
				if _, set := t[k]; !set && u == true {
					p := k
					if path != "" {
						p = path + "." + k
					}
					out[p] = "(known after apply)"
				}
			}
		}
	case []any:
		for i, e := range t {
			u, s := child("", i, e)
			flattenPlanned(fmt.Sprintf("%s[%d]", path, i), e, u, s, false, out)
		}
	default:
		if path == "" {
			return
		}
		data, _ := json.Marshal(t)
		out[path] = string(data)
	}
}

// previewLen is how many characters of a planned value are shown.
const previewLen = 60

// previewLead is how many equal characters a preview shows before the
// first one that differs.
const previewLead = 20

// previews shortens two different planned values for display. When the
// shortened values would look the same, both show the part where they
// differ.
func previews(a, b string) (string, string) {
	ra, rb := []rune(a), []rune(b)
	pa, pb := clip(ra, 0), clip(rb, 0)
	if pa != pb {
		return pa, pb
	}
	i := 0
	for i < len(ra) && i < len(rb) && ra[i] == rb[i] {
		i++
	}
	start := max(0, i-previewLead)
	return clip(ra, start), clip(rb, start)
}

// clip shows a value from the character start on, at most previewLen
// characters, with "..." where it leaves text out.
func clip(r []rune, start int) string {
	lead := ""
	if start > 0 {
		lead = "..."
	}
	rest := r[min(start, len(r)):]
	if len(rest) <= previewLen {
		return lead + string(rest)
	}
	return lead + string(rest[:previewLen-3]) + "..."
}

func unknownChildren(u any) bool {
	m, ok := u.(map[string]any)
	return ok && len(m) > 0
}

// FormatPlanDeltas renders deltas for the agent; first and second name
// the plans, such as "the previous plan" and "this plan".
func FormatPlanDeltas(deltas []PlanDelta, first, second string, limit int) string {
	var b strings.Builder
	for i, d := range deltas {
		if i == limit {
			fmt.Fprintf(&b, "- and %d more objects\n", len(deltas)-limit)
			break
		}
		b.WriteString("- " + d.Address + ": ")
		switch {
		case d.Before != d.After:
			fmt.Fprintf(&b, "%s in %s, %s in %s", d.Before, first, d.After, second)
		default:
			fmt.Fprintf(&b, "%s in both", d.After)
		}
		if strings.Join(d.ReplaceBefore, ",") != strings.Join(d.ReplaceAfter, ",") {
			if len(d.ReplaceBefore) > 0 {
				fmt.Fprintf(&b, "; replaced in %s because of %s", first, strings.Join(d.ReplaceBefore, ", "))
			}
			if len(d.ReplaceAfter) > 0 {
				fmt.Fprintf(&b, "; replaced in %s because of %s", second, strings.Join(d.ReplaceAfter, ", "))
			}
		}
		if len(d.Attrs) > 0 {
			var parts []string
			for _, a := range d.Attrs {
				if a.Before == "" && a.After == "" {
					parts = append(parts, a.Path)
					continue
				}
				parts = append(parts, fmt.Sprintf("%s %s -> %s", a.Path, a.Before, a.After))
			}
			b.WriteString("; planned values differ: " + strings.Join(parts, "; "))
		}
		b.WriteString("\n")
	}
	return b.String()
}
