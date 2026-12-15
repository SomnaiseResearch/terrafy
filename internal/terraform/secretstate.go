package terraform

import (
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	tfjson "github.com/hashicorp/terraform-json"
)

// SecretsInState finds secrets a file puts into the state although the
// provider version in use offers a way to keep them out: marking a value
// sensitive only hides it in the output, the state still holds it in plain
// text. It reports, from the loaded schemas alone:
//
//   - a sensitive argument that has a write-only twin (password and
//     password_wo): Terraform never stores write-only arguments;
//   - a data source with sensitive attributes whose type also exists as an
//     ephemeral resource (aws_secretsmanager_secret_version): ephemeral
//     values are not stored;
//   - a generator resource whose only sensitive attributes are computed
//     (random_password.result) and that exists as an ephemeral resource.
//
// Blocks whose provider schema is not loaded are skipped.
func SecretsInState(path string, src []byte, m *Module, loaded map[string]Loaded) []Issue {
	if len(loaded) == 0 {
		return nil
	}
	f, diags := hclparse.NewParser().ParseHCL(src, path)
	if diags.HasErrors() || f == nil {
		return nil
	}
	body, ok := f.Body.(*hclsyntax.Body)
	if !ok {
		return nil
	}
	var issues []Issue
	for _, blk := range body.Blocks {
		if (blk.Type != "resource" && blk.Type != "data") || len(blk.Labels) < 2 {
			continue
		}
		typ := blk.Labels[0]
		explicit := ""
		if p, ok := blk.Body.Attributes["provider"]; ok {
			explicit = strings.TrimSpace(string(src[p.Expr.Range().Start.Byte:p.Expr.Range().End.Byte]))
		}
		_, source := m.ProviderFor(typ, explicit)
		l, ok := loaded[FullAddress(source)]
		if !ok || l.Schema == nil {
			continue
		}
		provider := strings.TrimPrefix(l.Address, "registry.terraform.io/") + " " + l.Version
		_, ephemeral := l.Schema.EphemeralResourceSchemas[typ]
		switch blk.Type {
		case "resource":
			sch := l.Schema.ResourceSchemas[typ]
			if sch == nil || sch.Block == nil {
				continue
			}
			address := typ + "." + blk.Labels[1]
			names := make([]string, 0, len(blk.Body.Attributes))
			for name := range blk.Body.Attributes {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				attr := sch.Block.Attributes[name]
				twin := sch.Block.Attributes[name+"_wo"]
				if attr == nil || !attr.Sensitive || attr.WriteOnly || twin == nil || !twin.WriteOnly {
					continue
				}
				msg := fmt.Sprintf("%q is stored in the state in plain text; %s offers %q, a write-only argument Terraform never stores", name, provider, name+"_wo")
				if v := sch.Block.Attributes[name+"_wo_version"]; v != nil {
					msg += fmt.Sprintf(" (change %q to update the value)", name+"_wo_version")
				}
				issues = append(issues, Issue{File: path, Line: blk.Body.Attributes[name].SrcRange.Start.Line, Severity: "warning", Address: address,
					Message: msg + "; needs Terraform 1.11 or later"})
			}
			if ephemeral && generatesSecret(sch) {
				issues = append(issues, Issue{File: path, Line: blk.TypeRange.Start.Line, Severity: "warning", Address: address,
					Message: fmt.Sprintf("%s keeps the value it generates in the state; %s has the ephemeral resource %q, which generates one that is never stored (pass it to write-only arguments); needs Terraform 1.10 or later", typ, provider, typ)})
			}
		case "data":
			sch := l.Schema.DataSourceSchemas[typ]
			if !ephemeral || sch == nil || sch.Block == nil {
				continue
			}
			var secret []string
			for name, a := range sch.Block.Attributes {
				if a.Sensitive {
					secret = append(secret, name)
				}
			}
			if len(secret) == 0 {
				continue
			}
			sort.Strings(secret)
			issues = append(issues, Issue{File: path, Line: blk.TypeRange.Start.Line, Severity: "warning", Address: "data." + typ + "." + blk.Labels[1],
				Message: fmt.Sprintf("the data source stores %s in the state; %s has the ephemeral resource %q, whose values are never stored (pass them to write-only arguments); needs Terraform 1.10 or later",
					strings.Join(secret, ", "), provider, typ)})
		}
	}
	return issues
}

// generatesSecret reports whether a resource's sensitive attributes are all
// computed by the provider (random_password.result), so it is a generator
// rather than a resource that stores a value the configuration sets.
func generatesSecret(sch *tfjson.Schema) bool {
	found := false
	for _, a := range sch.Block.Attributes {
		if !a.Sensitive {
			continue
		}
		if a.Optional || a.Required || !a.Computed {
			return false
		}
		found = true
	}
	return found
}
