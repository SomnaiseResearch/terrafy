package terraform

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// WriteOnlyChange moves the secrets of a module into write-only arguments,
// which Terraform passes to the provider and never stores in the plan or
// the state.
type WriteOnlyChange struct {
	// Moved are the arguments rewritten: "aws_db_instance.main: password -> password_wo".
	Moved []string
	// Ephemeral are the variables marked ephemeral, used only in
	// write-only arguments now.
	Ephemeral []string
	Notes     []string
	// Files are the new contents, by absolute path.
	Files map[string][]byte
}

// MoveToWriteOnly rewrites every argument of a module that has a
// write-only twin in the provider schema (password and password_wo):
// the value moves to the twin, its _wo_version is set to 1, and a
// variable used only in such arguments becomes ephemeral.
func MoveToWriteOnly(m *Module, loaded map[string]Loaded) (*WriteOnlyChange, error) {
	c := &WriteOnlyChange{Files: map[string][]byte{}}
	twin := func(typ, attr string) (string, bool) {
		for _, l := range loaded {
			if l.Schema == nil {
				continue
			}
			sch := l.Schema.ResourceSchemas[typ]
			if sch == nil || sch.Block == nil {
				continue
			}
			if t := sch.Block.Attributes[attr+"_wo"]; t != nil && t.WriteOnly {
				_, versioned := sch.Block.Attributes[attr+"_wo_version"]
				return attr + "_wo", versioned
			}
		}
		return "", false
	}
	type parsedFile struct {
		path string
		src  []byte
		f    *hclwrite.File
	}
	var files []parsedFile
	woVars := map[string]bool{} // variables now read in write-only arguments
	for _, name := range m.Files {
		if !strings.HasSuffix(name, ".tf") {
			continue
		}
		path := filepath.Join(m.Dir, name)
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		f, diags := hclwrite.ParseConfig(src, name, hcl.InitialPos)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s: %s", name, diags.Error())
		}
		for _, b := range f.Body().Blocks() {
			if b.Type() != "resource" || len(b.Labels()) != 2 {
				continue
			}
			typ, rname := b.Labels()[0], b.Labels()[1]
			attrs := b.Body().Attributes()
			var names []string
			for a := range attrs {
				names = append(names, a)
			}
			sort.Strings(names)
			for _, a := range names {
				wo, versioned := twin(typ, a)
				if wo == "" || attrs[wo] != nil {
					continue
				}
				toks := attrs[a].Expr().BuildTokens(nil)
				for _, v := range varRefs(toks) {
					woVars[v] = true
				}
				b.Body().RemoveAttribute(a)
				b.Body().SetAttributeRaw(wo, toks)
				if versioned && attrs[wo+"_version"] == nil {
					b.Body().SetAttributeValue(wo+"_version", cty.NumberIntVal(1))
				}
				c.Moved = append(c.Moved, fmt.Sprintf("%s.%s: %s -> %s", typ, rname, a, wo))
				if strings.Contains(string(toks.Bytes()), "random_password.") {
					c.Notes = append(c.Notes, fmt.Sprintf("%s.%s reads a random_password, whose result the state still holds: generate it with ephemeral \"random_password\" (Terraform 1.10, hashicorp/random 3.7 or later) and read ephemeral.random_password.<name>.result", typ, rname))
				}
			}
		}
		files = append(files, parsedFile{path, src, f})
	}
	if len(c.Moved) == 0 {
		return c, nil
	}
	// A variable can be ephemeral when every use is a write-only argument.
	other := map[string]bool{}
	for _, pf := range files {
		for _, b := range pf.f.Body().Blocks() {
			collectOtherVarUses(b, other)
		}
		for _, a := range pf.f.Body().Attributes() {
			for _, v := range varRefs(a.Expr().BuildTokens(nil)) {
				other[v] = true
			}
		}
	}
	for _, pf := range files {
		for _, b := range pf.f.Body().Blocks() {
			if b.Type() != "variable" || len(b.Labels()) != 1 {
				continue
			}
			name := b.Labels()[0]
			if !woVars[name] {
				continue
			}
			if other[name] {
				c.Notes = append(c.Notes, fmt.Sprintf("var.%s is also used outside write-only arguments, so it cannot be ephemeral", name))
				continue
			}
			if b.Body().GetAttribute("ephemeral") == nil {
				b.Body().SetAttributeValue("ephemeral", cty.True)
				c.Ephemeral = append(c.Ephemeral, "var."+name)
			}
		}
	}
	for _, pf := range files {
		out := hclwrite.Format(pf.f.Bytes())
		if string(out) != string(pf.src) {
			c.Files[pf.path] = out
		}
	}
	c.Notes = append(c.Notes,
		"write-only arguments need Terraform 1.11 or later (required_version), ephemeral variables 1.10",
		"the old value stays in the state until the next apply: rotate it, since everyone who read the state could see it",
		"to change the secret later, set the new value and raise its _wo_version: Terraform cannot see a write-only value change")
	sort.Strings(c.Moved)
	return c, nil
}

// collectOtherVarUses records the variables a block reads outside the
// write-only arguments.
func collectOtherVarUses(b *hclwrite.Block, other map[string]bool) {
	for name, a := range b.Body().Attributes() {
		if strings.HasSuffix(name, "_wo") || b.Type() == "variable" {
			continue
		}
		for _, v := range varRefs(a.Expr().BuildTokens(nil)) {
			other[v] = true
		}
	}
	for _, nb := range b.Body().Blocks() {
		collectOtherVarUses(nb, other)
	}
}

// varRefs names the variables an expression reads.
func varRefs(toks hclwrite.Tokens) []string {
	var out []string
	for i := 0; i+2 < len(toks); i++ {
		if toks[i].Type == hclsyntax.TokenIdent && string(toks[i].Bytes) == "var" && toks[i+1].Type == hclsyntax.TokenDot && toks[i+2].Type == hclsyntax.TokenIdent {
			if i > 0 && toks[i-1].Type == hclsyntax.TokenDot {
				continue
			}
			out = append(out, string(toks[i+2].Bytes))
		}
	}
	return out
}
