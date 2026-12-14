package tf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
)

// Draft builds a starting point exclusively from the installed provider's
// required fields. Optional security controls still need a separate review.
func Draft(ctx context.Context, p *project.Project, provider, kind, name, label string) (string, error) {
	if !hclsyntax.ValidIdentifier(name) || !hclsyntax.ValidIdentifier(label) {
		return "", errors.New("use a valid Terraform type and local name")
	}
	block, _, err := loadBlock(ctx, p, provider, kind, name)
	if err != nil {
		return "", err
	}
	return draftBlock(*block, kind, name, label)
}

func draftBlock(b schemaBlock, kind, name, label string) (string, error) {
	var variables, resource strings.Builder
	inputs := map[string]bool{}
	fmt.Fprintf(&resource, "%s %q %q {\n", kind, name, label)
	var emit func(schemaBlock, string) error
	emit = func(block schemaBlock, prefix string) error {
		for _, key := range slices.Sorted(maps.Keys(block.Attributes)) {
			attr := block.Attributes[key]
			if !attr.Required {
				continue
			}
			var typ any
			if json.Unmarshal(attr.Type, &typ) != nil {
				return fmt.Errorf("%s requires a nested input, inspect its schema", key)
			}
			constraint, err := typeConstraint(typ)
			if err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			input := prefix + "_" + key
			if !hclsyntax.ValidIdentifier(key) || inputs[input] {
				return fmt.Errorf("invalid or duplicate input %q", input)
			}
			inputs[input] = true
			fmt.Fprintf(&variables, "variable %q {\n description = %q\n type = %s\n nullable = false\n", input, "Required "+strings.ReplaceAll(key, "_", " ")+" for "+name+"."+label+".", constraint)
			if attr.Sensitive || secretName.MatchString(key) || attr.WriteOnly {
				variables.WriteString(" sensitive = true\n")
			}
			if attr.WriteOnly {
				variables.WriteString(" ephemeral = true\n")
			}
			variables.WriteString("}\n\n")
			fmt.Fprintf(&resource, "%s = var.%s\n", key, input)
		}
		for _, key := range slices.Sorted(maps.Keys(block.Blocks)) {
			child := block.Blocks[key]
			if child.Min > 8 || !hclsyntax.ValidIdentifier(key) {
				return errors.New("unusual schema cardinality or name, inspect manually")
			}
			for i := 0; i < child.Min; i++ {
				if resource.Len() > 64000 {
					return errors.New("required structure is too large")
				}
				fmt.Fprintf(&resource, "%s {\n", key)
				if err := emit(child.Block, fmt.Sprintf("%s_%s_%d", prefix, key, i+1)); err != nil {
					return err
				}
				resource.WriteString("}\n")
			}
		}
		return nil
	}
	if err := emit(b, label); err != nil {
		return "", err
	}
	resource.WriteString("}\n")
	src := hclwrite.Format([]byte(variables.String() + resource.String()))
	if _, d := Parse("draft.tf", src); d.HasErrors() {
		return "", errors.New("schema cannot be represented safely as native HCL")
	}
	return string(src), nil
}

func typeConstraint(v any) (string, error) {
	if s, ok := v.(string); ok && (s == "bool" || s == "string" || s == "number") {
		return s, nil
	}
	if t, ok := v.([]any); ok && len(t) == 2 {
		switch t[0] {
		case "list", "map", "set":
			inner, err := typeConstraint(t[1])
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s(%s)", t[0], inner), nil
		case "object":
			if attrs, ok := t[1].(map[string]any); ok {
				var fields []string
				for _, k := range slices.Sorted(maps.Keys(attrs)) {
					if !hclsyntax.ValidIdentifier(k) {
						return "", errors.New("unsupported object key")
					}
					sub, err := typeConstraint(attrs[k])
					if err != nil {
						return "", err
					}
					fields = append(fields, k+" = "+sub)
				}
				return "object({" + strings.Join(fields, ", ") + "})", nil
			}
		}
	}
	return "", errors.New("unsupported type, inspect provider schema")
}
