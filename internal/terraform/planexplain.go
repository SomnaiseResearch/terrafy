package terraform

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
)

// AttrDiff is one attribute a planned change sets.
type AttrDiff struct {
	Path   string `json:"path"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	// Unknown is set when the value is known only after apply.
	Unknown bool `json:"unknown,omitempty"`
	// Forces is set when the change of this attribute replaces the object.
	Forces bool `json:"forces,omitempty"`
	// Formatting is set when before and after differ only in formatting
	// or order (JSON whitespace and key order, a reordered list): the
	// usual cause of a diff that comes back after every apply.
	Formatting bool `json:"formatting,omitempty"`
}

// ResourceExplanation is what a plan does to one object and why.
type ResourceExplanation struct {
	Address string     `json:"address"`
	Action  string     `json:"action"`
	Diffs   []AttrDiff `json:"diffs,omitempty"`
	// UnknownBecause explains the unknown values that come from other
	// objects: attribute -> the reasons.
	UnknownBecause map[string][]string `json:"unknown_because,omitempty"`
	// Reads are the objects its configuration references; ReadBy the
	// ones whose configuration references it.
	Reads  []string `json:"reads,omitempty"`
	ReadBy []string `json:"read_by,omitempty"`
}

// ExplainResource explains the planned change of one object.
func ExplainResource(p *tfjson.Plan, addr string) (*ResourceExplanation, error) {
	var rc *tfjson.ResourceChange
	for _, c := range p.ResourceChanges {
		if c.Address == addr {
			rc = c
		}
	}
	if rc == nil || rc.Change == nil {
		return nil, fmt.Errorf("the plan has no change for %s", addr)
	}
	e := &ResourceExplanation{Address: addr, Action: vplanAction(rc.Change.Actions), UnknownBecause: map[string][]string{}}
	forces := map[string]bool{}
	for _, path := range rc.Change.ReplacePaths {
		forces[pathString(path)] = true
	}
	diffPlanValues("", rc.Change.Before, rc.Change.After, rc.Change.AfterUnknown, rc.Change.BeforeSensitive, rc.Change.AfterSensitive, forces, &e.Diffs)
	refs := configRefs(p)
	for attr, list := range refs[addr] {
		for _, ref := range specific(list) {
			if !hasString(e.Reads, objectOf(ref)) {
				e.Reads = append(e.Reads, objectOf(ref))
			}
			for _, d := range e.Diffs {
				if d.Unknown && topAttr(d.Path) == attr {
					if why := unknownReason(p, ref); why != "" && !hasString(e.UnknownBecause[attr], why) {
						e.UnknownBecause[attr] = append(e.UnknownBecause[attr], why)
					}
				}
			}
		}
	}
	for other, attrs := range refs {
		for _, list := range attrs {
			for _, ref := range list {
				if objectOf(ref) == baseAddress(addr) && !hasString(e.ReadBy, other) {
					e.ReadBy = append(e.ReadBy, other)
				}
			}
		}
	}
	sort.Strings(e.Reads)
	sort.Strings(e.ReadBy)
	return e, nil
}

// FormattingOnly names the planned updates whose every change is only
// formatting or order: perpetual diff candidates.
func FormattingOnly(p *tfjson.Plan) []string {
	var out []string
	for _, rc := range p.ResourceChanges {
		if rc.Change == nil || vplanAction(rc.Change.Actions) != "update" {
			continue
		}
		var diffs []AttrDiff
		diffPlanValues("", rc.Change.Before, rc.Change.After, rc.Change.AfterUnknown, rc.Change.BeforeSensitive, rc.Change.AfterSensitive, nil, &diffs)
		if len(diffs) == 0 {
			continue
		}
		all := true
		var attrs []string
		for _, d := range diffs {
			if !d.Formatting {
				all = false
				break
			}
			attrs = append(attrs, d.Path)
		}
		if all {
			out = append(out, rc.Address+" ("+strings.Join(attrs, ", ")+")")
		}
	}
	return out
}

// diffPlanValues walks before and after and records what differs.
func diffPlanValues(path string, before, after, unknown, bSens, aSens any, forces map[string]bool, out *[]AttrDiff) {
	if isTrue(unknown) {
		*out = append(*out, AttrDiff{Path: path, Before: render(before, bSens), Unknown: true, Forces: forces[path]})
		return
	}
	bm, bok := before.(map[string]any)
	am, aok := after.(map[string]any)
	if bok && aok || (bok && after == nil) || (aok && before == nil) {
		keys := map[string]bool{}
		for k := range bm {
			keys[k] = true
		}
		for k := range am {
			keys[k] = true
		}
		um, _ := unknown.(map[string]any)
		bs, _ := bSens.(map[string]any)
		as, _ := aSens.(map[string]any)
		// Values set at apply are only in after_unknown.
		for k, u := range um {
			if isTrue(u) {
				keys[k] = true
			}
		}
		var names []string
		for k := range keys {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			diffPlanValues(join(path, k), bm[k], am[k], um[k], bs[k], as[k], forces, out)
		}
		return
	}
	if reflect.DeepEqual(before, after) {
		return
	}
	d := AttrDiff{Path: path, Before: render(before, bSens), After: render(after, aSens), Forces: forces[path]}
	d.Formatting = sameExceptFormatting(before, after)
	*out = append(*out, d)
}

func join(path, k string) string {
	if path == "" {
		return k
	}
	return path + "." + k
}

// sameExceptFormatting holds for two JSON documents that parse to the
// same value, and for lists with the same items in another order.
func sameExceptFormatting(a, b any) bool {
	as, aok := a.(string)
	bs, bok := b.(string)
	if aok && bok {
		var x, y any
		if json.Unmarshal([]byte(as), &x) == nil && json.Unmarshal([]byte(bs), &y) == nil {
			return reflect.DeepEqual(normalizeJSON(x), normalizeJSON(y))
		}
		return false
	}
	al, aok := a.([]any)
	bl, bok := b.([]any)
	if aok && bok && len(al) == len(bl) {
		key := func(v any) string { d, _ := json.Marshal(normalizeJSON(v)); return string(d) }
		ak := make([]string, len(al))
		bk := make([]string, len(bl))
		for i := range al {
			ak[i], bk[i] = key(al[i]), key(bl[i])
		}
		sort.Strings(ak)
		sort.Strings(bk)
		return reflect.DeepEqual(ak, bk)
	}
	return false
}

// normalizeJSON makes IAM-style documents comparable: a single string
// and a list of that one string mean the same, and lists are compared
// without order.
func normalizeJSON(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, x := range t {
			out[k] = normalizeJSON(x)
		}
		return out
	case []any:
		if len(t) == 1 {
			return normalizeJSON(t[0])
		}
		items := make([]string, len(t))
		for i, x := range t {
			d, _ := json.Marshal(normalizeJSON(x))
			items[i] = string(d)
		}
		sort.Strings(items)
		return items
	}
	return v
}

func render(v, sensitive any) string {
	if isTrue(sensitive) {
		return "(sensitive)"
	}
	if v == nil {
		return "null"
	}
	d, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	s := string(d)
	if len(s) > 240 {
		s = s[:240] + "..."
	}
	return s
}

// configRefs maps each object of the plan's configuration (root module
// and module calls) to its attributes' references, as full addresses.
func configRefs(p *tfjson.Plan) map[string]map[string][]string {
	out := map[string]map[string][]string{}
	if p.Config == nil || p.Config.RootModule == nil {
		return out
	}
	var walk func(prefix string, m *tfjson.ConfigModule)
	walk = func(prefix string, m *tfjson.ConfigModule) {
		for _, r := range m.Resources {
			attrs := map[string][]string{}
			for attr, ex := range r.Expressions {
				if ex == nil || ex.ExpressionData == nil {
					continue
				}
				for _, ref := range ex.References {
					if strings.HasPrefix(ref, "var.") || strings.HasPrefix(ref, "local.") || strings.HasPrefix(ref, "count.") || strings.HasPrefix(ref, "each.") || strings.HasPrefix(ref, "path.") {
						attrs[attr] = append(attrs[attr], ref)
						continue
					}
					attrs[attr] = append(attrs[attr], prefix+ref)
				}
			}
			out[prefix+r.Address] = attrs
		}
		for name, call := range m.ModuleCalls {
			if call != nil && call.Module != nil {
				walk(prefix+"module."+name+".", call.Module)
			}
		}
	}
	walk("", p.Config.RootModule)
	return out
}

// objectOf cuts an attribute reference to its object:
// aws_lambda_function.fn.arn gives aws_lambda_function.fn.
func objectOf(ref string) string {
	parts := strings.Split(ref, ".")
	i := 0
	for i+1 < len(parts) && parts[i] == "module" {
		i += 2
	}
	n := 2
	if i < len(parts) && parts[i] == "data" {
		n = 3
	}
	if i+n > len(parts) {
		return ref
	}
	return strings.Join(parts[:i+n], ".")
}

func baseAddress(addr string) string {
	if i := strings.LastIndexByte(addr, '['); i > 0 && strings.HasSuffix(addr, "]") {
		return addr[:i]
	}
	return addr
}

// unknownReason says why a reference has no value at plan time.
func unknownReason(p *tfjson.Plan, ref string) string {
	obj := objectOf(ref)
	attr := strings.TrimPrefix(strings.TrimPrefix(ref, obj), ".")
	for _, rc := range p.ResourceChanges {
		if rc.Change == nil || rc.Address != obj && baseAddress(rc.Address) != obj {
			continue
		}
		name := rc.Address // the instance, when the reference names one
		act := vplanAction(rc.Change.Actions)
		switch {
		case act == "create":
			return fmt.Sprintf("%s is created in this plan, so %s is set at apply", name, orWhole(attr))
		case act == "replace":
			return fmt.Sprintf("%s is replaced in this plan, so %s is set again at apply", name, orWhole(attr))
		case act == "update" && attr != "":
			if u, ok := rc.Change.AfterUnknown.(map[string]any); ok && isTrue(u[topAttr(attr)]) {
				return fmt.Sprintf("%s is updated and the provider sets %s at apply", name, attr)
			}
		case act == "read":
			return fmt.Sprintf("%s is read at apply, because its arguments are not known before", name)
		}
	}
	if strings.HasPrefix(ref, "var.") || strings.HasPrefix(ref, "local.") {
		return ref + " depends on values known only at apply"
	}
	return ""
}

func orWhole(attr string) string {
	if attr == "" {
		return "the whole object"
	}
	return attr
}

// EvalInPlan evaluates an expression with the plan's values, as terraform
// console would after the plan: the value, or why it is unknown.
func EvalInPlan(p *tfjson.Plan, expr string) (string, []string, error) {
	x, diags := hclsyntax.ParseExpression([]byte(expr), "expression", hcl.InitialPos)
	if diags.HasErrors() {
		return "", nil, fmt.Errorf("%s", diags.Error())
	}
	vars := map[string]cty.Value{}
	for name, v := range p.Variables {
		if v != nil {
			vars[name] = toCty(v.Value, nil)
		}
	}
	root := map[string]map[string]cty.Value{}
	data := map[string]map[string]cty.Value{}
	unknown := map[string]any{}
	for _, rc := range p.ResourceChanges {
		if rc.Change != nil && rc.ModuleAddress == "" {
			unknown[rc.Address] = rc.Change.AfterUnknown
		}
	}
	if p.PlannedValues != nil && p.PlannedValues.RootModule != nil {
		for _, r := range p.PlannedValues.RootModule.Resources {
			v := toCty(r.AttributeValues, unknown[r.Address])
			target := root
			if r.Mode == tfjson.DataResourceMode {
				target = data
			}
			if target[r.Type] == nil {
				target[r.Type] = map[string]cty.Value{}
			}
			switch k := r.Index.(type) {
			case nil:
				target[r.Type][r.Name] = v
			case float64:
				// Counted objects become a list, in order.
				prev := target[r.Type][r.Name]
				var items []cty.Value
				if prev.IsKnown() && !prev.IsNull() && prev.Type().IsTupleType() {
					items = prev.AsValueSlice()
				}
				for len(items) <= int(k) {
					items = append(items, cty.DynamicVal)
				}
				items[int(k)] = v
				target[r.Type][r.Name] = cty.TupleVal(items)
			case string:
				prev := target[r.Type][r.Name]
				m := map[string]cty.Value{}
				if prev.IsKnown() && !prev.IsNull() && prev.Type().IsObjectType() {
					m = prev.AsValueMap()
				}
				m[k] = v
				target[r.Type][r.Name] = cty.ObjectVal(m)
			}
		}
	}
	ctxVars := map[string]cty.Value{"var": cty.ObjectVal(vars)}
	for typ, names := range root {
		ctxVars[typ] = cty.ObjectVal(names)
	}
	dataTypes := map[string]cty.Value{}
	for typ, names := range data {
		dataTypes[typ] = cty.ObjectVal(names)
	}
	ctxVars["data"] = cty.ObjectVal(dataTypes)
	ctx := &hcl.EvalContext{Variables: ctxVars, Functions: consoleFunctions}
	v, diags := x.Value(ctx)
	var notes []string
	for _, tr := range x.Variables() {
		ref := traversalString(tr)
		if why := unknownReason(p, ref); why != "" {
			notes = append(notes, ref+": "+why)
		}
	}
	if diags.HasErrors() {
		return "", notes, fmt.Errorf("%s", diags.Error())
	}
	if !v.IsWhollyKnown() {
		return "(known after apply)", notes, nil
	}
	return renderCty(v), notes, nil
}

func traversalString(t hcl.Traversal) string {
	var parts []string
	for _, s := range t {
		switch x := s.(type) {
		case hcl.TraverseRoot:
			parts = append(parts, x.Name)
		case hcl.TraverseAttr:
			parts = append(parts, x.Name)
		case hcl.TraverseIndex:
			if x.Key.Type() == cty.Number {
				f, _ := x.Key.AsBigFloat().Float64()
				parts[len(parts)-1] += "[" + strconv.Itoa(int(f)) + "]"
			} else if x.Key.Type() == cty.String {
				parts[len(parts)-1] += "[" + strconv.Quote(x.Key.AsString()) + "]"
			}
		}
	}
	return strings.Join(parts, ".")
}

// toCty converts a JSON value of a plan into a cty value; parts the plan
// marks unknown become unknown.
func toCty(v any, unknown any) cty.Value {
	if isTrue(unknown) {
		return cty.DynamicVal
	}
	switch t := v.(type) {
	case nil:
		return cty.NullVal(cty.DynamicPseudoType)
	case bool:
		return cty.BoolVal(t)
	case float64:
		return cty.NumberFloatVal(t)
	case string:
		return cty.StringVal(t)
	case []any:
		ul, _ := unknown.([]any)
		items := make([]cty.Value, len(t))
		for i, x := range t {
			var u any
			if i < len(ul) {
				u = ul[i]
			}
			items[i] = toCty(x, u)
		}
		if len(items) == 0 {
			return cty.EmptyTupleVal
		}
		return cty.TupleVal(items)
	case map[string]any:
		um, _ := unknown.(map[string]any)
		m := map[string]cty.Value{}
		for k, x := range t {
			m[k] = toCty(x, um[k])
		}
		for k, u := range um {
			if _, ok := m[k]; !ok && isTrue(u) {
				m[k] = cty.DynamicVal
			}
		}
		return cty.ObjectVal(m)
	}
	return cty.DynamicVal
}

func renderCty(v cty.Value) string {
	if v.IsNull() {
		return "null"
	}
	switch {
	case v.Type() == cty.String:
		return strconv.Quote(v.AsString())
	case v.Type() == cty.Number:
		return v.AsBigFloat().Text('f', -1)
	case v.Type() == cty.Bool:
		return strconv.FormatBool(v.True())
	}
	var parts []string
	if v.CanIterateElements() {
		isObj := v.Type().IsObjectType() || v.Type().IsMapType()
		for it := v.ElementIterator(); it.Next(); {
			k, e := it.Element()
			if isObj {
				parts = append(parts, k.AsString()+" = "+renderCty(e))
			} else {
				parts = append(parts, renderCty(e))
			}
		}
		if isObj {
			return "{ " + strings.Join(parts, ", ") + " }"
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return v.GoString()
}

// consoleFunctions are the functions plan expressions use most.
var consoleFunctions = map[string]function.Function{
	"length": stdlib.LengthFunc, "lower": stdlib.LowerFunc, "upper": stdlib.UpperFunc, "concat": stdlib.ConcatFunc,
	"merge": stdlib.MergeFunc, "keys": stdlib.KeysFunc, "values": stdlib.ValuesFunc, "contains": stdlib.ContainsFunc,
	"jsonencode": stdlib.JSONEncodeFunc, "jsondecode": stdlib.JSONDecodeFunc, "format": stdlib.FormatFunc, "join": stdlib.JoinFunc,
	"split": stdlib.SplitFunc, "replace": stdlib.ReplaceFunc, "coalesce": stdlib.CoalesceFunc, "flatten": stdlib.FlattenFunc,
	"distinct": stdlib.DistinctFunc, "element": stdlib.ElementFunc, "lookup": stdlib.LookupFunc, "max": stdlib.MaxFunc,
	"min": stdlib.MinFunc, "substr": stdlib.SubstrFunc, "trimspace": stdlib.TrimSpaceFunc, "tostring": stdlib.MakeToFunc(cty.String),
	"tonumber": stdlib.MakeToFunc(cty.Number), "tolist": stdlib.MakeToFunc(cty.List(cty.DynamicPseudoType)), "toset": stdlib.MakeToFunc(cty.Set(cty.DynamicPseudoType)),
	"regex": stdlib.RegexFunc, "can": function.New(&function.Spec{}),
}

func hasString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// specific drops a reference to a whole object when the list also names
// one of its attributes: Terraform lists aws_iam_role.fn.arn and
// aws_iam_role.fn for the same use.
func specific(refs []string) []string {
	var out []string
	for _, r := range refs {
		finer := false
		for _, o := range refs {
			if o != r && strings.HasPrefix(o, r+".") {
				finer = true
				break
			}
		}
		if !finer {
			out = append(out, r)
		}
	}
	return out
}
