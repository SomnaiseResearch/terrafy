package terraform

import (
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

// Issue is a problem found by a static check.
type Issue struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Severity string `json:"severity"` // error or warning
	Address  string `json:"address,omitempty"`
	Message  string `json:"message"`
}

func (i Issue) String() string {
	return fmt.Sprintf("%s:%d: %s: %s", i.File, i.Line, i.Severity, i.Message)
}

var topLevelMeta = map[string]bool{"count": true, "for_each": true, "provider": true, "depends_on": true}
var metaBlocks = map[string]bool{"lifecycle": true, "provisioner": true, "connection": true}

// CheckFile checks resource, data and ephemeral blocks of one file against
// the loaded provider schemas. Blocks whose provider schema is not loaded
// are skipped, so the check never guesses.
func CheckFile(path string, src []byte, m *Module, loaded map[string]Loaded) []Issue {
	f, diags := hclparse.NewParser().ParseHCL(src, path)
	var issues []Issue
	for _, d := range diags {
		line := 0
		if d.Subject != nil {
			line = d.Subject.Start.Line
		}
		sev := "warning"
		if d.Severity == 1 { // hcl.DiagError
			sev = "error"
		}
		issues = append(issues, Issue{File: path, Line: line, Severity: sev, Message: strings.TrimSpace(d.Summary + ": " + d.Detail)})
	}
	if f == nil || len(loaded) == 0 {
		return issues
	}
	body, ok := f.Body.(*hclsyntax.Body)
	if !ok {
		return issues
	}
	for _, blk := range body.Blocks {
		var kind string
		switch blk.Type {
		case "resource":
			kind = "resource"
		case "data":
			kind = "data"
		case "ephemeral":
			kind = "ephemeral"
		default:
			continue
		}
		if len(blk.Labels) < 2 {
			continue
		}
		typ := blk.Labels[0]
		explicit := ""
		if p, ok := blk.Body.Attributes["provider"]; ok {
			explicit = strings.TrimSpace(string(src[p.Expr.Range().Start.Byte:p.Expr.Range().End.Byte]))
		}
		_, source := m.ProviderFor(typ, explicit)
		addr := FullAddress(source)
		l, ok := loaded[addr]
		if !ok {
			continue
		}
		res, found := Find(map[string]Loaded{addr: l}, kind, typ)
		address := typ + "." + blk.Labels[1]
		if kind == "data" {
			address = "data." + address
		}
		if !found {
			msg := fmt.Sprintf("%s %q does not exist in %s %s", kind, typ, strings.TrimPrefix(addr, "registry.terraform.io/"), l.Version)
			if len(res.Suggestions) > 0 {
				msg += "; did you mean " + strings.Join(res.Suggestions, ", ") + "?"
			}
			issues = append(issues, Issue{File: path, Line: blk.TypeRange.Start.Line, Severity: "error", Address: address, Message: msg})
			continue
		}
		if res.Schema.Block == nil {
			continue
		}
		if res.Schema.Block.Deprecated {
			issues = append(issues, Issue{File: path, Line: blk.TypeRange.Start.Line, Severity: "warning", Address: address,
				Message: fmt.Sprintf("%s %q is deprecated in %s %s", kind, typ, strings.TrimPrefix(addr, "registry.terraform.io/"), l.Version)})
		}
		issues = append(issues, checkBody(path, address, "", blk.Body, res.Schema.Block, true)...)
	}
	sort.SliceStable(issues, func(i, j int) bool { return issues[i].Line < issues[j].Line })
	return issues
}

func checkBody(path, address, prefix string, body *hclsyntax.Body, schema *tfjson.SchemaBlock, top bool) []Issue {
	var issues []Issue
	known := make([]string, 0, len(schema.Attributes)+len(schema.NestedBlocks))
	for n := range schema.Attributes {
		known = append(known, n)
	}
	for n := range schema.NestedBlocks {
		known = append(known, n)
	}
	dynamicLabels := map[string]bool{}
	for _, inner := range body.Blocks {
		if inner.Type == "dynamic" && len(inner.Labels) > 0 {
			dynamicLabels[inner.Labels[0]] = true
		}
	}
	for name, attr := range body.Attributes {
		if top && topLevelMeta[name] {
			continue
		}
		a, ok := schema.Attributes[name]
		if !ok {
			if _, isBlock := schema.NestedBlocks[name]; isBlock {
				// Some legacy providers accept attribute syntax for blocks.
				continue
			}
			msg := fmt.Sprintf("unsupported argument %q", prefix+name)
			if s := Suggest(name, known, 3); len(s) > 0 {
				msg += "; did you mean " + strings.Join(s, ", ") + "?"
			}
			issues = append(issues, Issue{File: path, Line: attr.SrcRange.Start.Line, Severity: "error", Address: address, Message: msg})
			continue
		}
		if a.Computed && !a.Optional && !a.Required {
			issues = append(issues, Issue{File: path, Line: attr.SrcRange.Start.Line, Severity: "error", Address: address,
				Message: fmt.Sprintf("%q is read-only (computed by the provider) and cannot be set", prefix+name)})
		}
		if a.Deprecated {
			issues = append(issues, Issue{File: path, Line: attr.SrcRange.Start.Line, Severity: "warning", Address: address,
				Message: fmt.Sprintf("%q is deprecated; check tf_docs for its replacement", prefix+name)})
		}
	}
	for _, inner := range body.Blocks {
		if top && metaBlocks[inner.Type] {
			continue
		}
		if inner.Type == "dynamic" {
			if len(inner.Labels) == 0 {
				continue
			}
			label := inner.Labels[0]
			bt, ok := schema.NestedBlocks[label]
			if !ok {
				issues = append(issues, Issue{File: path, Line: inner.TypeRange.Start.Line, Severity: "error", Address: address,
					Message: fmt.Sprintf("dynamic %q: there is no %q block type here", label, prefix+label)})
				continue
			}
			for _, c := range inner.Body.Blocks {
				if c.Type == "content" && bt.Block != nil {
					issues = append(issues, checkBody(path, address, prefix+label+".", c.Body, bt.Block, false)...)
				}
			}
			continue
		}
		bt, ok := schema.NestedBlocks[inner.Type]
		if !ok {
			if a, isAttr := schema.Attributes[inner.Type]; isAttr && attrAsBlock(a) {
				// Legacy providers declare some blocks as list or set of
				// objects (aws_security_group ingress); Terraform accepts
				// block syntax for them. Check the arguments inside.
				elem := a.AttributeType.ElementType()
				for name, attr := range inner.Body.Attributes {
					if !elem.HasAttribute(name) {
						issues = append(issues, Issue{File: path, Line: attr.NameRange.Start.Line, Severity: "error", Address: address,
							Message: fmt.Sprintf("unsupported argument %q in %s", name, prefix+inner.Type) + suggestFrom(name, elem)})
					}
				}
				continue
			}
			if a, isAttr := schema.Attributes[inner.Type]; isAttr {
				hint := "write it as an argument: " + inner.Type + " = ..."
				if a.AttributeNestedType != nil || a.AttributeType.IsObjectType() || a.AttributeType.IsMapType() {
					hint = "it is an argument, write " + inner.Type + " = { ... } with an equals sign"
				}
				issues = append(issues, Issue{File: path, Line: inner.TypeRange.Start.Line, Severity: "error", Address: address,
					Message: fmt.Sprintf("%q is not a block; %s", prefix+inner.Type, hint)})
				continue
			}
			msg := fmt.Sprintf("unsupported block type %q", prefix+inner.Type)
			if s := Suggest(inner.Type, known, 3); len(s) > 0 {
				msg += "; did you mean " + strings.Join(s, ", ") + "?"
			}
			issues = append(issues, Issue{File: path, Line: inner.TypeRange.Start.Line, Severity: "error", Address: address, Message: msg})
			continue
		}
		if bt.Block != nil {
			if bt.Block.Deprecated {
				issues = append(issues, Issue{File: path, Line: inner.TypeRange.Start.Line, Severity: "warning", Address: address,
					Message: fmt.Sprintf("block %q is deprecated; check tf_docs for its replacement", prefix+inner.Type)})
			}
			issues = append(issues, checkBody(path, address, prefix+inner.Type+".", inner.Body, bt.Block, false)...)
		}
	}
	// Required arguments and blocks.
	for name, a := range schema.Attributes {
		if !a.Required {
			continue
		}
		if _, ok := body.Attributes[name]; ok {
			continue
		}
		hasBlock := false
		for _, inner := range body.Blocks {
			if inner.Type == name {
				hasBlock = true
			}
		}
		if hasBlock {
			continue
		}
		issues = append(issues, Issue{File: path, Line: body.SrcRange.Start.Line, Severity: "error", Address: address,
			Message: fmt.Sprintf("missing required argument %q", prefix+name)})
	}
	for name, bt := range schema.NestedBlocks {
		if bt.MinItems == 0 || dynamicLabels[name] {
			continue
		}
		present := 0
		for _, inner := range body.Blocks {
			if inner.Type == name {
				present++
			}
		}
		if _, asAttr := body.Attributes[name]; asAttr {
			present = int(bt.MinItems)
		}
		if present < int(bt.MinItems) {
			issues = append(issues, Issue{File: path, Line: body.SrcRange.Start.Line, Severity: "error", Address: address,
				Message: fmt.Sprintf("missing required block %q (at least %d)", prefix+name, bt.MinItems)})
		}
	}
	return issues
}

// attrAsBlock reports whether an attribute may be written as blocks: a list
// or set of objects without a nested type (attributes-as-blocks mode).
func attrAsBlock(a *tfjson.SchemaAttribute) bool {
	if a == nil || a.AttributeNestedType != nil {
		return false
	}
	t := a.AttributeType
	return (t.IsListType() || t.IsSetType()) && t.ElementType().IsObjectType()
}

func suggestFrom(name string, obj cty.Type) string {
	var names []string
	for k := range obj.AttributeTypes() {
		names = append(names, k)
	}
	if s := Suggest(name, names, 3); len(s) > 0 {
		return "; did you mean " + strings.Join(s, ", ") + "?"
	}
	return ""
}
