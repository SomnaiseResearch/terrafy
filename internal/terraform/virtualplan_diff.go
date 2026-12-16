package terraform

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"
)

// ObjectChange is what a virtual plan does to one object.
type ObjectChange struct {
	Address         string `json:"address"`
	PreviousAddress string `json:"previous_address,omitempty"`
	Type            string `json:"type"`
	// Action is create, update, replace, delete, forget (a removed block:
	// the object stays and leaves the state) or move (nothing else
	// changes).
	Action     string       `json:"action"`
	Risk       string       `json:"risk,omitempty"`
	Notes      []string     `json:"notes,omitempty"`
	Attributes []AttrChange `json:"attributes,omitempty"`
}

// AttrChange is one changed value: an argument, or a part of a JSON
// document in an argument (policy.Statement[0].Action).
type AttrChange struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// DataChange is a data source of the root module that the change adds,
// removes or reads with other arguments.
type DataChange struct {
	Address    string       `json:"address"`
	Action     string       `json:"action"`
	Attributes []AttrChange `json:"attributes,omitempty"`
}

// OutputChange is a changed output of the root module.
type OutputChange struct {
	Name   string `json:"name"`
	Action string `json:"action"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

var actionRank = map[string]int{"delete": 0, "replace": 1, "update": 2, "create": 3, "forget": 4, "move": 5}

var instanceKeyRE = regexp.MustCompile(`\[[^\]]*\]`)

// build fills Objects, Data and Outputs from the plan. protected holds the
// configuration addresses with prevent_destroy = true in the base version.
func (v *VirtualPlan) build(schemas *tfjson.ProviderSchemas, protected map[string]bool) {
	rated := map[string]Change{}
	if v.Analysis != nil {
		for _, c := range v.Analysis.Changes {
			rated[c.Address] = c
		}
	}
	for _, rc := range v.Plan.ResourceChanges {
		if rc.Change == nil || rc.Mode == tfjson.DataResourceMode {
			continue
		}
		moved := rc.PreviousAddress != "" && rc.PreviousAddress != rc.Address
		act := vplanAction(rc.Change.Actions)
		if act == "no-op" {
			if !moved {
				continue
			}
			act = "move"
		}
		oc := ObjectChange{Address: rc.Address, Type: rc.Type, Action: act}
		if moved {
			oc.PreviousAddress = rc.PreviousAddress
		}
		if c, ok := rated[rc.Address]; ok && act != "move" && act != "forget" {
			oc.Risk = c.Risk
			for _, n := range c.Notes {
				if !strings.HasPrefix(n, "moved from ") {
					oc.Notes = append(oc.Notes, n)
				}
			}
		}
		if act == "update" || act == "replace" {
			diffValues(&oc.Attributes, "", rc.Change.Before, rc.Change.After, rc.Change.AfterUnknown, rc.Change.BeforeSensitive, rc.Change.AfterSensitive)
			own := rc.Address
			if moved {
				own = rc.PreviousAddress
			}
			nameTokens(oc.Attributes, instanceKeyRE.ReplaceAllString(own, ""))
		}
		if act == "delete" && protected[instanceKeyRE.ReplaceAllString(rc.Address, "")] {
			oc.Risk = "critical"
			oc.Notes = append([]string{"had prevent_destroy = true in the base version; with its block removed, nothing stops this destroy"}, oc.Notes...)
		}
		v.Objects = append(v.Objects, oc)
	}
	sort.SliceStable(v.Objects, func(i, j int) bool {
		a, b := v.Objects[i], v.Objects[j]
		if actionRank[a.Action] != actionRank[b.Action] {
			return actionRank[a.Action] < actionRank[b.Action]
		}
		return a.Address < b.Address
	})
	var names []string
	for name := range v.Plan.OutputChanges {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ch := v.Plan.OutputChanges[name]
		act := vplanAction(ch.Actions)
		if act == "no-op" {
			continue
		}
		if addr, ok := dataAddressOfOutput(name); ok {
			dc := DataChange{Address: addr, Action: act}
			if act == "update" {
				typ := strings.SplitN(strings.TrimPrefix(addr, "data."), ".", 2)[0]
				diffData(&dc.Attributes, ch.Before, ch.After, dataArguments(schemas, typ))
				if len(dc.Attributes) == 0 {
					continue
				}
			}
			v.Data = append(v.Data, dc)
			continue
		}
		o := OutputChange{Name: name, Action: act}
		if act != "create" {
			o.Before = renderValue(ch.Before, ch.BeforeSensitive)
		}
		if act != "delete" {
			o.After = renderValue(ch.After, ch.AfterSensitive)
			if isTrue(ch.AfterUnknown) {
				o.After = "(known after apply)"
			}
		}
		v.Outputs = append(v.Outputs, o)
	}
}

// nameTokens shows mock values of computed strings by what they are: an
// object's own computed value as "(computed)", another object's as
// "(aws_sqs_queue.jobs.arn)".
func nameTokens(attrs []AttrChange, own string) {
	name := func(v, path string) string {
		if !strings.HasPrefix(v, `"`+computedToken) || !strings.HasSuffix(v, `"`) {
			return v
		}
		ref := v[len(computedToken)+1 : len(v)-1]
		if ref == own+"."+path {
			return "(computed)"
		}
		return "(" + ref + ")"
	}
	for i := range attrs {
		attrs[i].Before = name(attrs[i].Before, attrs[i].Path)
		attrs[i].After = name(attrs[i].After, attrs[i].Path)
	}
}

// markReplacements turns the updates the real provider replaces into
// replacements. Only a replacement forced by an argument the change
// changed counts: the mocked state holds placeholder values the provider
// may treat differently, so other replacements would be its artifacts.
func (v *VirtualPlan) markReplacements(real *tfjson.Plan) {
	forced := map[string][]string{}
	for _, rc := range real.ResourceChanges {
		if rc.Change == nil || !rc.Change.Actions.Replace() {
			continue
		}
		for _, p := range rc.Change.ReplacePaths {
			forced[rc.Address] = append(forced[rc.Address], pathString(p))
		}
	}
	for i := range v.Objects {
		o := &v.Objects[i]
		paths := forced[o.Address]
		if o.Action != "update" || len(paths) == 0 {
			continue
		}
		changed := map[string]bool{}
		for _, a := range o.Attributes {
			changed[topAttr(a.Path)] = true
		}
		var because []string
		for _, p := range paths {
			if changed[topAttr(p)] {
				because = append(because, p)
			}
		}
		if len(because) == 0 {
			continue
		}
		sort.Strings(because)
		o.Action = "replace"
		o.Notes = append([]string{"the provider replaces it: " + strings.Join(because, ", ") + " cannot change in place"}, o.Notes...)
		if isStateful(o.Type) {
			o.Risk = "critical"
		} else if o.Risk != "critical" {
			o.Risk = "high"
		}
	}
	sort.SliceStable(v.Objects, func(i, j int) bool {
		a, b := v.Objects[i], v.Objects[j]
		if actionRank[a.Action] != actionRank[b.Action] {
			return actionRank[a.Action] < actionRank[b.Action]
		}
		return a.Address < b.Address
	})
}

// topAttr is the top-level attribute of a path: tags of tags.Name,
// ingress of ingress[0].cidr_blocks.
func topAttr(path string) string {
	if i := strings.IndexAny(path, ".["); i > 0 {
		return path[:i]
	}
	return path
}

func vplanAction(acts tfjson.Actions) string {
	for _, a := range acts {
		if a == "forget" {
			return "forget"
		}
	}
	return actionOf(acts)
}

// dataArguments returns, for a data source type, its arguments (what a
// configuration sets) with whether each is sensitive. Computed-only
// attributes are left out: their mocked values only follow the arguments.
// Policy documents, which the real provider computes, also leave out
// their id, a hash of the document.
func dataArguments(schemas *tfjson.ProviderSchemas, typ string) map[string]bool {
	out := map[string]bool{}
	if schemas == nil {
		return nil
	}
	for _, ps := range schemas.Schemas {
		ds := ps.DataSourceSchemas[typ]
		if ds == nil || ds.Block == nil {
			continue
		}
		for name, a := range ds.Block.Attributes {
			if (a.Required || a.Optional) && !(typ == "aws_iam_policy_document" && a.Computed) {
				out[name] = a.Sensitive
			}
		}
		for name := range ds.Block.NestedBlocks {
			out[name] = false
		}
		return out
	}
	return nil
}

// diffData compares a data source's object before and after on its
// arguments; args nil compares everything but masks it all.
func diffData(out *[]AttrChange, before, after any, args map[string]bool) {
	bm, _ := before.(map[string]any)
	am, _ := after.(map[string]any)
	if args == nil {
		if !reflect.DeepEqual(before, after) {
			*out = append(*out, AttrChange{Path: "(arguments)", Before: "(sensitive)", After: "(sensitive)"})
		}
		return
	}
	names := make([]string, 0, len(args))
	for n := range args {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		var sens any
		if args[n] {
			sens = true
		}
		diffValues(out, n, bm[n], am[n], nil, sens, sens)
	}
}

// diffValues appends the leaves where before and after differ. unknown,
// bs and as are the after_unknown, before_sensitive and after_sensitive
// structures of the same shape. A string that holds a JSON document is
// compared by its structure, so a policy shows which statement changed.
func diffValues(out *[]AttrChange, path string, before, after, unknown, bs, as any) {
	if isTrue(unknown) {
		if before != nil {
			*out = append(*out, AttrChange{Path: path, Before: renderValue(before, bs), After: "(known after apply)"})
		}
		return
	}
	if bm, ok := before.(map[string]any); ok {
		if am, ok := after.(map[string]any); ok {
			keys := map[string]bool{}
			for k := range bm {
				keys[k] = true
			}
			for k := range am {
				keys[k] = true
			}
			names := make([]string, 0, len(keys))
			for k := range keys {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				diffValues(out, joinPath(path, k), bm[k], am[k], member(unknown, k), member(bs, k), member(as, k))
			}
			return
		}
	}
	if bl, ok := before.([]any); ok {
		if al, ok := after.([]any); ok && len(bl) == len(al) {
			for i := range bl {
				diffValues(out, path+"["+strconv.Itoa(i)+"]", bl[i], al[i], element(unknown, i), element(bs, i), element(as, i))
			}
			return
		}
	}
	if reflect.DeepEqual(before, after) {
		return
	}
	if b, ok := before.(string); ok && !hasTrue(bs) && !hasTrue(as) {
		if a, ok := after.(string); ok {
			if bj, aj, ok := jsonDocuments(b, a); ok {
				var sub []AttrChange
				diffValues(&sub, path, bj, aj, nil, nil, nil)
				if len(sub) > 0 {
					*out = append(*out, sub...)
					return
				}
				// Only formatting changed.
				*out = append(*out, AttrChange{Path: path, Before: "(same document, other formatting)", After: "(same document, other formatting)"})
				return
			}
		}
	}
	*out = append(*out, AttrChange{Path: path, Before: renderValue(before, bs), After: renderValue(after, as)})
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	if isIdent(key) {
		return path + "." + key
	}
	return path + "[" + strconv.Quote(key) + "]"
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || r == '-' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

func member(v any, k string) any {
	if m, ok := v.(map[string]any); ok {
		return m[k]
	}
	return v // true covers the whole value
}

func element(v any, i int) any {
	if l, ok := v.([]any); ok {
		if i < len(l) {
			return l[i]
		}
		return nil
	}
	return v
}

func isTrue(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

// hasTrue reports whether a sensitivity structure marks any part.
func hasTrue(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case map[string]any:
		for _, e := range t {
			if hasTrue(e) {
				return true
			}
		}
	case []any:
		for _, e := range t {
			if hasTrue(e) {
				return true
			}
		}
	}
	return false
}

// jsonDocuments parses two strings that both hold a JSON object or array.
func jsonDocuments(a, b string) (any, any, bool) {
	ta, tb := strings.TrimSpace(a), strings.TrimSpace(b)
	if !(strings.HasPrefix(ta, "{") || strings.HasPrefix(ta, "[")) || !(strings.HasPrefix(tb, "{") || strings.HasPrefix(tb, "[")) {
		return nil, nil, false
	}
	var ja, jb any
	if json.Unmarshal([]byte(ta), &ja) != nil || json.Unmarshal([]byte(tb), &jb) != nil {
		return nil, nil, false
	}
	return ja, jb, true
}

// renderValue renders a value in one line, sensitive parts hidden.
func renderValue(v, sens any) string {
	if hasTrue(sens) {
		return "(sensitive)"
	}
	if v == nil {
		return "null"
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return oneLineOf(string(data), 160)
}

// Counts summarizes the plan: "1 to add, 2 to change, 1 to destroy; 2
// moved, 1 forgotten".
func (v *VirtualPlan) Counts() string {
	n := map[string]int{}
	for _, o := range v.Objects {
		n[o.Action]++
		if o.Action != "move" && o.PreviousAddress != "" {
			n["move"]++
		}
	}
	parts := []string{
		fmt.Sprintf("%d to add", n["create"]),
		fmt.Sprintf("%d to change", n["update"]),
		fmt.Sprintf("%d to destroy", n["delete"]),
	}
	if n["replace"] > 0 {
		parts = append(parts, fmt.Sprintf("%d to replace", n["replace"]))
	}
	s := strings.Join(parts, ", ")
	var extra []string
	if n["move"] > 0 {
		extra = append(extra, fmt.Sprintf("%d moved", n["move"]))
	}
	if n["forget"] > 0 {
		extra = append(extra, fmt.Sprintf("%d forgotten", n["forget"]))
	}
	if len(extra) > 0 {
		s += "; " + strings.Join(extra, ", ")
	}
	return s
}

func indent(s, prefix string) string {
	return prefix + strings.ReplaceAll(s, "\n", "\n"+prefix)
}

var actionMark = map[string]string{"create": "+", "update": "~", "replace": "-/+", "delete": "-", "forget": "·", "move": "→"}

// Render writes the virtual plan for a terminal or a model: errors first,
// then each object with what changes, the data sources read with other
// arguments, the outputs and what the plan cannot see.
func (v *VirtualPlan) Render() string {
	var b strings.Builder
	if len(v.Errors) > 0 {
		b.WriteString("Terraform could not plan the change with mocked providers:\n")
		for _, e := range v.Errors {
			fmt.Fprintf(&b, "  ! %s\n", e)
		}
		if v.Plan == nil {
			return b.String()
		}
		b.WriteString("\n")
	}
	if v.BaseMissing {
		b.WriteString("The base version has no such module: every object is new.\n")
	}
	if !v.Changes() {
		switch {
		case len(v.Objects) > 0:
			b.WriteString("No infrastructure changes: the change only moves objects or removes them from the state.\n")
		default:
			b.WriteString("No changes: both versions describe the same objects with the same arguments.\n")
		}
	}
	fmt.Fprintf(&b, "Plan: %s.\n", v.Counts())
	for _, o := range v.Objects {
		line := fmt.Sprintf("  %s %s", actionMark[o.Action], o.Address)
		switch {
		case o.Action == "move":
			line = fmt.Sprintf("  %s %s %s (moved, nothing else changes)", o.PreviousAddress, actionMark["move"], o.Address)
		case o.Action == "forget":
			line += " leaves the state; the object stays (removed block)"
		case o.PreviousAddress != "":
			line += " (moved from " + o.PreviousAddress + ")"
		}
		if o.Risk == "critical" || o.Risk == "high" {
			line += " [" + o.Risk + "]"
		}
		b.WriteString(line + "\n")
		for _, n := range o.Notes {
			fmt.Fprintf(&b, "      note: %s\n", n)
		}
		shown := o.Attributes
		if len(shown) > 12 {
			shown = shown[:12]
		}
		for _, a := range shown {
			fmt.Fprintf(&b, "      %s: %s → %s\n", a.Path, a.Before, a.After)
		}
		if len(o.Attributes) > len(shown) {
			fmt.Fprintf(&b, "      … and %d more\n", len(o.Attributes)-len(shown))
		}
	}
	if len(v.MoveHints) > 0 {
		b.WriteString("\nIf a destroyed object and a new one are the same object, a moved block keeps it:\n")
		for _, h := range v.MoveHints {
			b.WriteString(indent(h, "  ") + "\n")
		}
	}
	if len(v.Data) > 0 {
		b.WriteString("\nData sources read differently (their mocked results stay the same, the real ones may not):\n")
		for _, d := range v.Data {
			switch d.Action {
			case "create":
				fmt.Fprintf(&b, "  + %s\n", d.Address)
			case "delete":
				fmt.Fprintf(&b, "  - %s\n", d.Address)
			default:
				fmt.Fprintf(&b, "  ~ %s\n", d.Address)
				for _, a := range d.Attributes {
					fmt.Fprintf(&b, "      %s: %s → %s\n", a.Path, a.Before, a.After)
				}
			}
		}
	}
	if len(v.Outputs) > 0 {
		b.WriteString("\nOutputs:\n")
		for _, o := range v.Outputs {
			switch o.Action {
			case "create":
				fmt.Fprintf(&b, "  + %s = %s\n", o.Name, o.After)
			case "delete":
				fmt.Fprintf(&b, "  - %s (was %s)\n", o.Name, o.Before)
			default:
				fmt.Fprintf(&b, "  ~ %s: %s → %s\n", o.Name, o.Before, o.After)
			}
		}
	}
	if len(v.Warnings) > 0 {
		b.WriteString("\nWarnings:\n")
		for _, w := range v.Warnings {
			fmt.Fprintf(&b, "  %s\n", w)
		}
	}
	if v.Replacements == "checked with the AWS provider" {
		b.WriteString("\nReplacements were checked with the real AWS provider, offline. Not in a virtual plan: what the provider normalizes\n" +
			"or defaults, or what only the cloud knows (drift, values from data sources).")
	} else {
		b.WriteString("\nNot in a virtual plan: providers are mocked, so it cannot tell which updates replace an object, what the provider\n" +
			"normalizes or defaults, or what only the cloud knows (drift, values from data sources).")
		if strings.HasPrefix(v.Replacements, "not checked: ") {
			b.WriteString(" Replacements " + v.Replacements + ".")
		}
	}
	if v.PolicyDocuments > 0 {
		b.WriteString(" The root module's policy documents are\ncomputed by the real AWS provider, offline.")
	}
	b.WriteString("\n")
	if len(v.Imports) > 0 {
		fmt.Fprintf(&b, "Import blocks are left out, since a mocked provider cannot import: %s.\n", strings.Join(v.Imports, ", "))
	}
	return b.String()
}

// Markdown renders the virtual plan for a pull request comment: the
// counts, the objects with what changes (destroys first), the moved
// blocks a reviewer should ask for, data sources, outputs and limits.
func (v *VirtualPlan) Markdown() string {
	var b strings.Builder
	code := func(s string) string { return "`" + strings.ReplaceAll(s, "`", "'") + "`" }
	if len(v.Errors) > 0 {
		b.WriteString("Terraform could not plan the change with mocked providers:\n\n")
		for _, e := range v.Errors {
			b.WriteString("- " + code(e) + "\n")
		}
		b.WriteString("\n")
		if v.Plan == nil {
			return b.String()
		}
	}
	if v.BaseMissing {
		b.WriteString("New root module: every object is new.\n\n")
	}
	fmt.Fprintf(&b, "**Plan:** %s.", v.Counts())
	switch {
	case !v.Changes() && len(v.Objects) > 0:
		b.WriteString(" No infrastructure changes: the branch only moves objects or removes them from the state.")
	case !v.Changes():
		b.WriteString(" No changes.")
	}
	b.WriteString("\n\n")
	const max = 25
	var moves []string
	shown := 0
	for _, o := range v.Objects {
		if o.Action == "move" {
			moves = append(moves, code(o.PreviousAddress)+" → "+code(o.Address))
			continue
		}
		if shown == max {
			continue
		}
		shown++
		var line string
		switch o.Action {
		case "delete":
			line = "🗑️ destroy " + code(o.Address)
		case "replace":
			line = "♻️ replace " + code(o.Address)
		case "update":
			line = "✏️ update " + code(o.Address)
		case "create":
			line = "➕ create " + code(o.Address)
		case "forget":
			line = "📤 " + code(o.Address) + " leaves the state; the object stays (removed block)"
		}
		if o.PreviousAddress != "" {
			line += " (moved from " + code(o.PreviousAddress) + ")"
		}
		if o.Risk == "critical" || o.Risk == "high" {
			line += " **" + o.Risk + "**"
		}
		var attrs []string
		for i, a := range o.Attributes {
			if i == 3 {
				attrs = append(attrs, fmt.Sprintf("and %d more", len(o.Attributes)-3))
				break
			}
			attrs = append(attrs, code(a.Path)+": "+code(a.Before)+" → "+code(a.After))
		}
		if len(attrs) > 0 {
			line += ": " + strings.Join(attrs, "; ")
		}
		b.WriteString("- " + line + "\n")
		for _, n := range o.Notes {
			if strings.Contains(n, "prevent_destroy") {
				b.WriteString("  - ⚠️ " + n + "\n")
			}
		}
	}
	if hidden := len(v.Objects) - len(moves) - shown; hidden > 0 {
		fmt.Fprintf(&b, "- and %d more objects (see the details)\n", hidden)
	}
	if len(moves) > 0 {
		if len(moves) <= 5 {
			b.WriteString("- ↪️ moved, nothing else changes: " + strings.Join(moves, ", ") + "\n")
		} else {
			fmt.Fprintf(&b, "- ↪️ %d objects moved, nothing else changes\n", len(moves))
		}
	}
	b.WriteString("\n")
	if len(v.MoveHints) > 0 {
		b.WriteString("If a destroyed object and a new one are the same object, a moved block keeps it:\n\n```hcl\n")
		b.WriteString(strings.Join(v.MoveHints, "\n\n") + "\n```\n\n")
	}
	if len(v.Data) > 0 {
		var ds []string
		for _, d := range v.Data {
			item := code(d.Address)
			if len(d.Attributes) > 0 {
				var paths []string
				for _, a := range d.Attributes {
					paths = append(paths, a.Path)
				}
				item += " (" + strings.Join(paths, ", ") + ")"
			}
			ds = append(ds, item)
		}
		b.WriteString("Data sources read with other arguments (the real results may differ): " + strings.Join(ds, ", ") + "\n\n")
	}
	if len(v.Outputs) > 0 {
		var os []string
		for _, o := range v.Outputs {
			mark := map[string]string{"create": "➕", "delete": "🗑️", "update": "✏️"}[o.Action]
			os = append(os, mark+" "+code(o.Name))
		}
		b.WriteString("Outputs: " + strings.Join(os, ", ") + "\n\n")
	}
	if shown < len(v.Objects)-len(moves) || len(moves) > 5 {
		fmt.Fprintf(&b, "<details><summary>Every object</summary>\n\n```text\n%s```\n\n</details>\n\n", v.Render())
	}
	return b.String()
}
