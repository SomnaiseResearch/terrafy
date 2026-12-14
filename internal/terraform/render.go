package terraform

import (
	"fmt"
	"sort"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

// TypeString renders a cty type the way Terraform type constraints read.
func TypeString(t cty.Type) string {
	switch {
	case t == cty.NilType:
		return "any"
	case t == cty.DynamicPseudoType:
		return "any"
	case t.IsPrimitiveType():
		return t.FriendlyNameForConstraint()
	case t.IsListType():
		return "list(" + TypeString(t.ElementType()) + ")"
	case t.IsSetType():
		return "set(" + TypeString(t.ElementType()) + ")"
	case t.IsMapType():
		return "map(" + TypeString(t.ElementType()) + ")"
	case t.IsObjectType():
		names := make([]string, 0, len(t.AttributeTypes()))
		for n := range t.AttributeTypes() {
			names = append(names, n)
		}
		sort.Strings(names)
		parts := make([]string, 0, len(names))
		for _, n := range names {
			parts = append(parts, n+"="+TypeString(t.AttributeType(n)))
		}
		return "object({" + strings.Join(parts, ", ") + "})"
	case t.IsTupleType():
		var parts []string
		for _, et := range t.TupleElementTypes() {
			parts = append(parts, TypeString(et))
		}
		return "tuple([" + strings.Join(parts, ", ") + "])"
	}
	return t.FriendlyName()
}

// RenderOptions tune schema rendering.
type RenderOptions struct {
	// Depth limits nested block expansion (default 4).
	Depth int
	// DescLen truncates descriptions (0 = 160, -1 = full).
	DescLen int
	// Computed includes read-only attributes.
	Computed bool
}

// RenderSchema prints a schema compactly for a model to read.
func RenderSchema(r LookupResult, o RenderOptions) string {
	if o.Depth <= 0 {
		o.Depth = 4
	}
	if o.DescLen == 0 {
		o.DescLen = 160
	}
	var b strings.Builder
	label := r.Kind
	if label == "data" {
		label = "data source"
	}
	fmt.Fprintf(&b, "%s %q (%s %s)\n", label, r.Type, strings.TrimPrefix(r.Provider, "registry.terraform.io/"), r.Version)
	if r.Schema == nil || r.Schema.Block == nil {
		b.WriteString("(empty schema)\n")
		return b.String()
	}
	if r.Schema.Block.Deprecated {
		b.WriteString("DEPRECATED: this type is deprecated in this provider version.\n")
	}
	if d := shortDesc(r.Schema.Block.Description, 400); d != "" {
		b.WriteString(d + "\n")
	}
	b.WriteString("\nLegend: R required, O optional, C computed (read-only unless also O), S sensitive, W write-only, D deprecated\n")
	renderBlock(&b, r.Schema.Block, "", 0, o)
	return b.String()
}

func shortDesc(d string, n int) string {
	d = strings.Join(strings.Fields(d), " ")
	if n > 0 && len(d) > n {
		d = d[:n-3] + "..."
	}
	return d
}

func attrFlags(a *tfjson.SchemaAttribute) string {
	var f []string
	switch {
	case a.Required:
		f = append(f, "R")
	case a.Optional && a.Computed:
		f = append(f, "O", "C")
	case a.Optional:
		f = append(f, "O")
	case a.Computed:
		f = append(f, "C")
	}
	if a.Sensitive {
		f = append(f, "S")
	}
	if a.WriteOnly {
		f = append(f, "W")
	}
	if a.Deprecated {
		f = append(f, "D")
	}
	return strings.Join(f, "")
}

func renderBlock(b *strings.Builder, blk *tfjson.SchemaBlock, indent string, depth int, o RenderOptions) {
	names := make([]string, 0, len(blk.Attributes))
	for n := range blk.Attributes {
		names = append(names, n)
	}
	// Required first, then optional, then computed; alphabetical within.
	rank := func(a *tfjson.SchemaAttribute) int {
		switch {
		case a.Required:
			return 0
		case a.Optional:
			return 1
		}
		return 2
	}
	sort.Slice(names, func(i, j int) bool {
		ai, aj := blk.Attributes[names[i]], blk.Attributes[names[j]]
		if rank(ai) != rank(aj) {
			return rank(ai) < rank(aj)
		}
		return names[i] < names[j]
	})
	var computedOnly []string
	for _, n := range names {
		a := blk.Attributes[n]
		if a.Computed && !a.Optional && !a.Required {
			computedOnly = append(computedOnly, n)
			if !o.Computed {
				continue
			}
		}
		typ := "any"
		if a.AttributeNestedType != nil {
			typ = nestedTypeString(a.AttributeNestedType)
		} else {
			typ = TypeString(a.AttributeType)
		}
		fmt.Fprintf(b, "%s%-4s %s: %s", indent, attrFlags(a), n, typ)
		if d := shortDesc(a.Description, o.DescLen); d != "" {
			b.WriteString("  # " + d)
		}
		b.WriteString("\n")
	}
	if !o.Computed && len(computedOnly) > 0 {
		fmt.Fprintf(b, "%sread-only: %s\n", indent, strings.Join(computedOnly, ", "))
	}
	blockNames := make([]string, 0, len(blk.NestedBlocks))
	for n := range blk.NestedBlocks {
		blockNames = append(blockNames, n)
	}
	sort.Strings(blockNames)
	for _, n := range blockNames {
		bt := blk.NestedBlocks[n]
		cardinality := string(bt.NestingMode)
		switch {
		case bt.MinItems > 0 && bt.MaxItems > 0:
			cardinality += fmt.Sprintf(", %d to %d", bt.MinItems, bt.MaxItems)
		case bt.MinItems > 0:
			cardinality += fmt.Sprintf(", at least %d", bt.MinItems)
		case bt.MaxItems > 0:
			cardinality += fmt.Sprintf(", at most %d", bt.MaxItems)
		}
		req := ""
		if bt.MinItems > 0 {
			req = "R"
		}
		dep := ""
		if bt.Block != nil && bt.Block.Deprecated {
			dep = " DEPRECATED"
		}
		fmt.Fprintf(b, "%s%-4s %s { ... }  # block (%s)%s\n", indent, req, n, cardinality, dep)
		if bt.Block != nil && depth+1 < o.Depth {
			renderBlock(b, bt.Block, indent+"      ", depth+1, o)
		}
	}
}

func nestedTypeString(n *tfjson.SchemaNestedAttributeType) string {
	names := make([]string, 0, len(n.Attributes))
	for k := range n.Attributes {
		names = append(names, k)
	}
	sort.Strings(names)
	var parts []string
	for _, k := range names {
		a := n.Attributes[k]
		t := "any"
		if a.AttributeNestedType != nil {
			t = nestedTypeString(a.AttributeNestedType)
		} else {
			t = TypeString(a.AttributeType)
		}
		parts = append(parts, k+"("+attrFlags(a)+")="+t)
	}
	obj := "{" + strings.Join(parts, ", ") + "}"
	switch n.NestingMode {
	case tfjson.SchemaNestingModeList:
		return "list(" + obj + ")"
	case tfjson.SchemaNestingModeSet:
		return "set(" + obj + ")"
	case tfjson.SchemaNestingModeMap:
		return "map(" + obj + ")"
	}
	return obj
}
