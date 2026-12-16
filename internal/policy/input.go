// Package policy evaluates Rego policies (embedded OPA) against a
// normalized view of Terraform resources built from configuration (no
// credentials needed) or from a plan. A built-in pack covers controls
// inspired by the CIS Foundations Benchmarks for AWS, Azure and Google
// Cloud; users add their own Rego.
package policy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/tryfunc"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
	ctyjson "github.com/zclconf/go-cty/cty/json"
)

// Resource is the normalized view policies read.
type Resource struct {
	Address string         `json:"address"`
	Type    string         `json:"type"`
	Name    string         `json:"name"`
	Mode    string         `json:"mode"` // managed or data
	File    string         `json:"file,omitempty"`
	Line    int            `json:"line,omitempty"`
	Values  map[string]any `json:"values"`
	// Unknown lists top-level attributes whose value is not known statically.
	Unknown []string `json:"unknown"`
	// Refs maps attributes to the resource addresses they reference.
	Refs map[string][]string `json:"refs"`
	// Ignored lists rule ids suppressed with terrafy:ignore comments.
	Ignored []string `json:"ignored"`
	// Expired are terrafy:ignore comments whose until= date has passed:
	// they suppress nothing any more.
	Expired []Expired `json:"expired,omitempty"`
	// Source holds the expression text of attributes whose value is not
	// known statically, so checks can still look at its literal parts.
	Source map[string]string `json:"source,omitempty"`
	// Dir names the module directory when inputs of several are merged.
	Dir string `json:"dir,omitempty"`
}

// Input is the policy input document.
type Input struct {
	Source    string     `json:"source"` // config or plan
	Resources []Resource `json:"resources"`
	// Moved lists moved blocks (configuration only).
	Moved []Move `json:"moved"`
	// Modules lists module calls with their source (configuration only).
	Modules []ModuleCall `json:"modules"`
	// Imports lists import blocks (configuration only).
	Imports []Import `json:"imports"`
	// Outputs lists output blocks with their value as text (configuration only).
	Outputs []Output `json:"outputs"`
	// Backends lists backend blocks (configuration only).
	Backends []Backend `json:"backends"`
	// Providers lists provider configuration blocks (configuration only).
	Providers []Provider `json:"providers"`
}

// Provider is one provider block with its known argument values.
type Provider struct {
	Name    string         `json:"name"`
	Alias   string         `json:"alias,omitempty"`
	Address string         `json:"address"`
	File    string         `json:"file"`
	Line    int            `json:"line"`
	Values  map[string]any `json:"values"`
	Unknown []string       `json:"unknown,omitempty"`
}

// Output is one output block; Value is the known value as a string or the
// expression source.
type Output struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Dir   string `json:"dir,omitempty"`
}

// Import is one import block; ID is empty when it is not a literal.
type Import struct {
	To string `json:"to"`
	ID string `json:"id"`
}

// Move is one moved block.
type Move struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// ModuleCall is one module block; Args holds each argument's value or
// expression source as text.
type ModuleCall struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	// Version is the version constraint of a registry module.
	Version string            `json:"version,omitempty"`
	Args    map[string]string `json:"args,omitempty"`
	Dir     string            `json:"dir,omitempty"`
}

// Backend is the backend block of a root module, with its arguments as text.
type Backend struct {
	Type   string            `json:"type"`
	Config map[string]string `json:"config,omitempty"`
	Dir    string            `json:"dir,omitempty"`
}

var ignoreRE = regexp.MustCompile(`terrafy:ignore:([A-Za-z0-9_\-]+(?:\s*,\s*[A-Za-z0-9_\-]+)*)([^\n]*)`)

// untilRE reads the end date of an exception: until=2027-03-01 (or
// expires=).
var untilRE = regexp.MustCompile(`(?i)\b(?:until|expires)\s*[=:]\s*(\d{4}-\d{2}-\d{2})`)

// Expired is an exception whose end date has passed.
type Expired struct {
	IDs   []string `json:"ids"`
	Until string   `json:"until"`
}

// today is the date exceptions are checked against; tests set it.
var today = func() time.Time { return time.Now() }

// expiredOn reads an exception's end date from the rest of its comment
// line and reports whether it has passed.
func expiredOn(rest string) (string, bool) {
	m := untilRE.FindStringSubmatch(rest)
	if m == nil {
		return "", false
	}
	until, err := time.Parse("2006-01-02", m[1])
	if err != nil {
		return "", false
	}
	// The exception holds through its last day.
	return m[1], today().After(until.Add(24 * time.Hour))
}

// FromConfig builds the input from the .tf files of one module directory.
func FromConfig(dir string) (*Input, error) {
	return fromConfig(dir, nil)
}

// FromConfigWithValues is FromConfig with the values variables get from
// an environment's variable files (HCL source text by name), so names
// built from them are known.
func FromConfigWithValues(dir string, values map[string]string) (*Input, error) {
	vals := map[string]cty.Value{}
	for name, text := range values {
		expr, diags := hclsyntax.ParseExpression([]byte(text), name, hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		if v, d := expr.Value(nil); !d.HasErrors() && v.IsWhollyKnown() {
			vals[name] = v
		}
	}
	return fromConfig(dir, vals)
}

func fromConfig(dir string, values map[string]cty.Value) (*Input, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	parser := hclparse.NewParser()
	type fileBody struct {
		name string
		src  []byte
		body *hclsyntax.Body
	}
	var files []fileBody
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tf") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		f, diags := parser.ParseHCL(src, path)
		if diags.HasErrors() || f == nil {
			continue
		}
		if b, ok := f.Body.(*hclsyntax.Body); ok {
			files = append(files, fileBody{e.Name(), src, b})
		}
	}
	// Evaluation context: variable defaults (or the values given) and
	// literal locals.
	vars := map[string]cty.Value{}
	locals := map[string]cty.Value{}
	pendingLocals := map[string]hclsyntax.Expression{}
	localExprs := map[string]hclsyntax.Expression{}
	localSrc := map[string]string{}
	for _, f := range files {
		for _, b := range f.body.Blocks {
			switch b.Type {
			case "variable":
				if len(b.Labels) == 1 {
					if v, ok := values[b.Labels[0]]; ok {
						vars[b.Labels[0]] = v
						continue
					}
					if a, ok := b.Body.Attributes["default"]; ok {
						if v, d := a.Expr.Value(nil); !d.HasErrors() && v.IsWhollyKnown() {
							vars[b.Labels[0]] = v
						}
					}
				}
			case "locals":
				for name, a := range b.Body.Attributes {
					pendingLocals[name] = a.Expr
					localExprs[name] = a.Expr
					if r := a.Expr.Range(); r.Start.Byte >= 0 && r.End.Byte <= len(f.src) && r.Start.Byte < r.End.Byte && r.End.Byte-r.Start.Byte < 64000 {
						localSrc[name] = string(f.src[r.Start.Byte:r.End.Byte])
					}
				}
			}
		}
	}
	// Locals may build on variables and on each other: evaluate them in
	// passes until nothing new resolves.
	for pass := 0; pass < 8 && len(pendingLocals) > 0; pass++ {
		lctx := &hcl.EvalContext{Variables: map[string]cty.Value{"var": cty.ObjectVal(vars), "local": cty.ObjectVal(locals)}, Functions: pureFunctions}
		progress := false
		for name, expr := range pendingLocals {
			if v, d := expr.Value(lctx); !d.HasErrors() && v.IsWhollyKnown() {
				locals[name] = v
				delete(pendingLocals, name)
				progress = true
			}
		}
		if !progress {
			break
		}
	}
	ctx := &hcl.EvalContext{Variables: map[string]cty.Value{"var": cty.ObjectVal(vars), "local": cty.ObjectVal(locals)}, Functions: pureFunctions}
	for name := range locals {
		delete(localSrc, name) // resolved locals are substituted by value
	}
	sc := refScope{vars: vars, locals: locals, localSrc: localSrc}
	in := &Input{Source: "config"}
	for _, f := range files {
		for _, b := range f.body.Blocks {
			switch {
			case b.Type == "provider" && len(b.Labels) == 1:
				pv := Provider{Name: b.Labels[0], Address: "provider." + b.Labels[0], File: f.name, Line: b.TypeRange.Start.Line}
				pv.Values, pv.Unknown = bodyValues(b.Body, ctx, map[string][]string{}, "", localExprs)
				if a, ok := pv.Values["alias"].(string); ok && a != "" {
					pv.Alias = a
					pv.Address += "." + a
				}
				in.Providers = append(in.Providers, pv)
				continue
			case b.Type == "moved":
				in.Moved = append(in.Moved, Move{From: traversalText(b.Body.Attributes["from"]), To: traversalText(b.Body.Attributes["to"])})
				continue
			case b.Type == "output" && len(b.Labels) == 1:
				out := Output{Name: b.Labels[0]}
				if a, ok := b.Body.Attributes["value"]; ok {
					if v, d := a.Expr.Value(ctx); !d.HasErrors() && v.IsKnown() && !v.IsNull() && v.Type() == cty.String {
						out.Value = v.AsString()
					} else {
						r := a.Expr.Range()
						if r.Start.Byte >= 0 && r.End.Byte <= len(f.src) && r.Start.Byte < r.End.Byte {
							out.Value = substituteKnown(string(f.src[r.Start.Byte:r.End.Byte]), sc)
						}
					}
				}
				in.Outputs = append(in.Outputs, out)
				continue
			case b.Type == "import":
				imp := Import{To: traversalText(b.Body.Attributes["to"])}
				if a, ok := b.Body.Attributes["id"]; ok {
					if v, d := a.Expr.Value(ctx); !d.HasErrors() && v.Type() == cty.String && v.IsKnown() && !v.IsNull() {
						imp.ID = v.AsString()
					}
				}
				in.Imports = append(in.Imports, imp)
				continue
			case b.Type == "module" && len(b.Labels) == 1:
				src := ""
				if a, ok := b.Body.Attributes["source"]; ok {
					if v, d := a.Expr.Value(nil); !d.HasErrors() && v.Type() == cty.String && v.IsKnown() && !v.IsNull() {
						src = v.AsString()
					}
				}
				call := ModuleCall{Name: b.Labels[0], Source: src, Args: map[string]string{}}
				if a, ok := b.Body.Attributes["version"]; ok {
					if v, d := a.Expr.Value(nil); !d.HasErrors() && v.Type() == cty.String && v.IsKnown() && !v.IsNull() {
						call.Version = v.AsString()
					}
				}
				for name, a := range b.Body.Attributes {
					if name == "source" || name == "version" {
						continue
					}
					call.Args[name] = attrText(a, f.src, ctx, sc)
				}
				in.Modules = append(in.Modules, call)
				continue
			case b.Type == "terraform":
				for _, nb := range b.Body.Blocks {
					if nb.Type == "backend" && len(nb.Labels) == 1 {
						be := Backend{Type: nb.Labels[0], Config: map[string]string{}}
						for name, a := range nb.Body.Attributes {
							be.Config[name] = attrText(a, f.src, ctx, sc)
						}
						in.Backends = append(in.Backends, be)
					}
				}
				continue
			}
			if (b.Type != "resource" && b.Type != "data") || len(b.Labels) != 2 {
				continue
			}
			r := Resource{
				Type:   b.Labels[0],
				Name:   b.Labels[1],
				Mode:   "managed",
				File:   f.name,
				Line:   b.TypeRange.Start.Line,
				Values: map[string]any{},
				Refs:   map[string][]string{},
			}
			r.Address = r.Type + "." + r.Name
			if b.Type == "data" {
				r.Mode = "data"
				r.Address = "data." + r.Address
			}
			r.Values, r.Unknown = bodyValues(b.Body, ctx, r.Refs, "", localExprs)
			r.Source = sourceOf(b.Body, f.src, r.Unknown, sc)
			start := leadingComments(f.src, b.Range().Start.Byte)
			text := string(f.src[start:min(b.Range().End.Byte, len(f.src))])
			for _, m := range ignoreRE.FindAllStringSubmatch(text, -1) {
				var ids []string
				for _, id := range strings.Split(m[1], ",") {
					if id = strings.TrimSpace(id); id != "" {
						ids = append(ids, id)
					}
				}
				if until, expired := expiredOn(m[2]); expired {
					r.Expired = append(r.Expired, Expired{IDs: ids, Until: until})
					continue
				}
				r.Ignored = append(r.Ignored, ids...)
			}
			in.Resources = append(in.Resources, r)
		}
	}
	sort.Slice(in.Resources, func(i, j int) bool { return in.Resources[i].Address < in.Resources[j].Address })
	return in, nil
}

// traversalText renders a moved block address such as aws_s3_bucket.b or
// module.x.aws_s3_bucket.b.
func traversalText(a *hclsyntax.Attribute) string {
	if a == nil {
		return ""
	}
	tr, diags := hcl.AbsTraversalForExpr(a.Expr)
	if diags.HasErrors() {
		return ""
	}
	var parts []string
	for _, step := range tr {
		switch t := step.(type) {
		case hcl.TraverseRoot:
			parts = append(parts, t.Name)
		case hcl.TraverseAttr:
			parts = append(parts, t.Name)
		case hcl.TraverseIndex:
			if t.Key.Type() == cty.String {
				parts[len(parts)-1] += "[\"" + t.Key.AsString() + "\"]"
			} else if t.Key.Type() == cty.Number {
				parts[len(parts)-1] += "[" + t.Key.AsBigFloat().Text('f', 0) + "]"
			}
		}
	}
	return strings.Join(parts, ".")
}

// attrText returns an attribute's value as text when it is a known string
// or number, else its source with known var and local values filled in.
func attrText(a *hclsyntax.Attribute, src []byte, ctx *hcl.EvalContext, sc refScope) string {
	if v, d := a.Expr.Value(ctx); !d.HasErrors() && v.IsWhollyKnown() && !v.IsNull() {
		switch v.Type() {
		case cty.String:
			return v.AsString()
		case cty.Number:
			return v.AsBigFloat().Text('f', -1)
		case cty.Bool:
			if v.True() {
				return "true"
			}
			return "false"
		}
	}
	r := a.Expr.Range()
	if r.Start.Byte >= 0 && r.End.Byte <= len(src) && r.Start.Byte < r.End.Byte {
		return substituteKnown(string(src[r.Start.Byte:r.End.Byte]), sc)
	}
	return ""
}

// sourceOf returns the source text of the unknown attributes of a block.
func sourceOf(body *hclsyntax.Body, src []byte, unknown []string, sc refScope) map[string]string {
	if len(unknown) == 0 {
		return nil
	}
	want := map[string]bool{}
	for _, u := range unknown {
		want[u] = true
	}
	out := map[string]string{}
	var walk func(b *hclsyntax.Body, prefix string)
	walk = func(b *hclsyntax.Body, prefix string) {
		for name, a := range b.Attributes {
			key := prefix + name
			if !want[key] {
				continue
			}
			r := a.Expr.Range()
			if r.Start.Byte >= 0 && r.End.Byte <= len(src) && r.Start.Byte < r.End.Byte && r.End.Byte-r.Start.Byte < 64000 {
				out[key] = substituteKnown(string(src[r.Start.Byte:r.End.Byte]), sc)
			}
		}
		for _, nb := range b.Blocks {
			walk(nb.Body, prefix+nb.Type+".")
		}
	}
	walk(body, "")
	return out
}

var refRE = regexp.MustCompile(`\b(var|local)\.([A-Za-z_][A-Za-z0-9_-]*)\b`)

// refScope holds what references in expression source can be replaced
// with: known variable defaults and locals, and the source text of locals
// that cannot be evaluated statically (they refer to resources).
type refScope struct {
	vars, locals map[string]cty.Value
	localSrc     map[string]string
}

// substituteKnown replaces var.x and local.x in expression source with
// their values when those are known strings, so checks see the literal
// text an interpolation produces ("repo:${local.repo}:*"). A local that
// refers to resources is replaced by its own source text, so a policy
// document kept in a local is checked as if it were written inline.
func substituteKnown(src string, sc refScope) string {
	return substituteDepth(src, sc, 0)
}

// maxSubstituted bounds the text one substitution may produce: locals that
// repeat each other can otherwise grow exponentially.
const maxSubstituted = 256 << 10

func substituteDepth(src string, sc refScope, depth int) string {
	budget := maxSubstituted - len(src)
	return refRE.ReplaceAllStringFunc(src, func(m string) string {
		if budget <= 0 {
			return m
		}
		r := substituteOne(m, sc, depth)
		budget -= len(r) - len(m)
		if budget < 0 {
			return m
		}
		return r
	})
}

func substituteOne(m string, sc refScope, depth int) string {
	sm := refRE.FindStringSubmatch(m)
	vals := sc.locals
	if sm[1] == "var" {
		vals = sc.vars
	}
	v, ok := vals[sm[2]]
	if !ok {
		if text, ok := sc.localSrc[sm[2]]; ok && sm[1] == "local" && depth < 3 {
			return substituteDepth(text, sc, depth+1)
		}
		return m
	}
	if !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
		return m
	}
	return v.AsString()
}

// leadingComments moves start back over the comment lines directly above a
// block, so "# terrafy:ignore:ID reason" can sit above the resource too.
func leadingComments(src []byte, start int) int {
	for start > 0 {
		prevEnd := start - 1 // the newline before the current line
		for prevEnd > 0 && src[prevEnd] != '\n' {
			prevEnd--
		}
		if prevEnd <= 0 {
			break
		}
		lineStart := prevEnd - 1
		for lineStart > 0 && src[lineStart-1] != '\n' {
			lineStart--
		}
		line := strings.TrimSpace(string(src[lineStart:prevEnd]))
		if !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "//") {
			break
		}
		start = lineStart
	}
	return start
}

// bodyValues converts a block body into plain values. Nested blocks become
// lists of objects, as in plan JSON. Attributes that cannot be evaluated
// statically are reported as unknown and their references recorded.
func bodyValues(body *hclsyntax.Body, ctx *hcl.EvalContext, refs map[string][]string, prefix string, localExprs map[string]hclsyntax.Expression) (map[string]any, []string) {
	values := map[string]any{}
	var unknown []string
	for name, attr := range body.Attributes {
		key := prefix + name
		for _, tr := range attr.Expr.Variables() {
			for _, addr := range refAddresses(tr, localExprs, 0) {
				refs[key] = appendUnique(refs[key], addr)
			}
		}
		v, diags := attr.Expr.Value(ctx)
		if diags.HasErrors() || !v.IsWhollyKnown() || v.IsNull() {
			unknown = append(unknown, key)
			continue
		}
		if g, ok := toGo(v); ok {
			values[name] = g
		} else {
			unknown = append(unknown, key)
		}
	}
	for _, nb := range body.Blocks {
		if nb.Type == "dynamic" || nb.Type == "lifecycle" || nb.Type == "provisioner" || nb.Type == "connection" {
			if nb.Type == "dynamic" && len(nb.Labels) == 1 {
				unknown = append(unknown, prefix+nb.Labels[0])
			}
			continue
		}
		child, childUnknown := bodyValues(nb.Body, ctx, refs, prefix+nb.Type+".", localExprs)
		list, _ := values[nb.Type].([]any)
		values[nb.Type] = append(list, child)
		unknown = append(unknown, childUnknown...)
	}
	return values, unknown
}

// pureFunctions are side-effect free functions Terraform also offers, so
// common expressions such as jsonencode({...}) can be evaluated statically.
var pureFunctions = map[string]function.Function{
	"jsonencode": stdlib.JSONEncodeFunc,
	"jsondecode": stdlib.JSONDecodeFunc,
	"lower":      stdlib.LowerFunc,
	"upper":      stdlib.UpperFunc,
	"concat":     stdlib.ConcatFunc,
	"merge":      stdlib.MergeFunc,
	"format":     stdlib.FormatFunc,
	"join":       stdlib.JoinFunc,
	"length":     stdlib.LengthFunc,
	"coalesce":   stdlib.CoalesceFunc,
	"flatten":    stdlib.FlattenFunc,
	"distinct":   stdlib.DistinctFunc,
	"keys":       stdlib.KeysFunc,
	"values":     stdlib.ValuesFunc,
	"contains":   stdlib.ContainsFunc,
	"lookup":     stdlib.LookupFunc,
	"replace":    stdlib.ReplaceFunc,
	"split":      stdlib.SplitFunc,
	"trimspace":  stdlib.TrimSpaceFunc,
	"min":        stdlib.MinFunc,
	"max":        stdlib.MaxFunc,
	"toset":      stdlib.MakeToFunc(cty.Set(cty.DynamicPseudoType)),
	"tolist":     stdlib.MakeToFunc(cty.List(cty.DynamicPseudoType)),
	"tomap":      stdlib.MakeToFunc(cty.Map(cty.DynamicPseudoType)),
	"tostring":   stdlib.MakeToFunc(cty.String),
	"tonumber":   stdlib.MakeToFunc(cty.Number),
	"tobool":     stdlib.MakeToFunc(cty.Bool),
	"element":    stdlib.ElementFunc,
	"slice":      stdlib.SliceFunc,
	"range":      stdlib.RangeFunc,
	"zipmap":     stdlib.ZipmapFunc,
	"compact":    stdlib.CompactFunc,
	"setunion":   stdlib.SetUnionFunc,
	"trim":       stdlib.TrimFunc,
	"substr":     stdlib.SubstrFunc,
	"title":      stdlib.TitleFunc,
	"try":        tryfunc.TryFunc,
	"can":        tryfunc.CanFunc,
}

// Functions returns the side-effect free functions the static evaluation
// offers, for other static evaluators. Callers must not change the map.
func Functions() map[string]function.Function { return pureFunctions }

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

// traversalAddress turns aws_s3_bucket.this.id into aws_s3_bucket.this.
// refAddresses returns the addresses a reference points at. A reference to
// a local is followed to the addresses the local refers to, so a policy
// document reached through a local still counts as referenced.
func refAddresses(tr hcl.Traversal, localExprs map[string]hclsyntax.Expression, depth int) []string {
	if addr := traversalAddress(tr); addr != "" {
		return []string{addr}
	}
	if tr.RootName() != "local" || len(tr) < 2 || depth >= 3 {
		return nil
	}
	a, ok := tr[1].(hcl.TraverseAttr)
	if !ok {
		return nil
	}
	e, ok := localExprs[a.Name]
	if !ok {
		return nil
	}
	var out []string
	for _, t := range e.Variables() {
		out = append(out, refAddresses(t, localExprs, depth+1)...)
	}
	return out
}

func traversalAddress(tr hcl.Traversal) string {
	if len(tr) < 2 {
		return ""
	}
	root := tr.RootName()
	switch root {
	case "var", "local", "each", "count", "path", "terraform", "self", "module":
		return ""
	}
	attr, ok := tr[1].(hcl.TraverseAttr)
	if !ok {
		return ""
	}
	if root == "data" {
		if len(tr) < 3 {
			return ""
		}
		name, ok := tr[2].(hcl.TraverseAttr)
		if !ok {
			return ""
		}
		return "data." + attr.Name + "." + name.Name
	}
	return root + "." + attr.Name
}

func toGo(v cty.Value) (any, bool) {
	data, err := ctyjson.Marshal(v, v.Type())
	if err != nil {
		return nil, false
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, false
	}
	return out, true
}

// FromPlan builds the input from a plan: planned values of everything that
// is created or updated, unknown attributes and configuration references.
func FromPlan(p *tfjson.Plan) *Input {
	in := &Input{Source: "plan"}
	refs := map[string]map[string][]string{}
	if p.Config != nil && p.Config.RootModule != nil {
		for _, cr := range p.Config.RootModule.Resources {
			m := map[string][]string{}
			for attr, ex := range cr.Expressions {
				if ex == nil || ex.ExpressionData == nil {
					continue
				}
				for _, ref := range ex.References {
					parts := strings.Split(ref, ".")
					if len(parts) >= 2 && parts[0] != "var" && parts[0] != "local" && parts[0] != "each" && parts[0] != "count" {
						addr := parts[0] + "." + parts[1]
						if parts[0] == "data" && len(parts) >= 3 {
							addr = "data." + parts[1] + "." + parts[2]
						}
						m[attr] = appendUnique(m[attr], addr)
					}
				}
			}
			refs[cr.Address] = m
		}
	}
	for _, rc := range p.ResourceChanges {
		if rc.Change == nil || rc.Change.Actions.Delete() && !rc.Change.Actions.Replace() {
			continue
		}
		after, _ := rc.Change.After.(map[string]any)
		if after == nil {
			after = map[string]any{}
		}
		r := Resource{Address: rc.Address, Type: rc.Type, Name: rc.Name, Mode: string(rc.Mode), Values: after, Refs: map[string][]string{}}
		if u, ok := rc.Change.AfterUnknown.(map[string]any); ok {
			for k, v := range u {
				if v == true {
					r.Unknown = append(r.Unknown, k)
				}
			}
		}
		base := rc.Address
		if i := strings.Index(base, "["); i >= 0 {
			base = base[:i]
		}
		if m, ok := refs[base]; ok {
			r.Refs = m
		}
		in.Resources = append(in.Resources, r)
	}
	return in
}
