package split

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// backendInfo is the old root's backend: its type and literal settings.
type backendInfo struct {
	kind    string            // s3, gcs, azurerm, local ("" counts as local)
	fields  map[string]string // literal settings
	partial bool              // some settings are not literal (partial configuration)
}

// readBackend reads the backend of the old root.
func readBackend(m *module) (backendInfo, error) {
	b := backendInfo{kind: "local", fields: map[string]string{}}
	for _, it := range m.items {
		if it.kind != "terraform" {
			continue
		}
		for _, inner := range it.block.Body.Blocks {
			switch {
			case inner.Type == "backend" && len(inner.Labels) == 1:
				b.kind = inner.Labels[0]
				for name, a := range inner.Body.Attributes {
					if s, ok := literalString(a); ok {
						b.fields[name] = s
					} else {
						b.partial = true
					}
				}
				if len(inner.Body.Attributes) == 0 {
					b.partial = true
				}
			case inner.Type == "cloud":
				return b, fmt.Errorf("the module runs in HCP Terraform (a cloud block): create the new workspace there and point the new root at it; Terrafy splits states of backends it can name (s3, gcs, azurerm, local)")
			}
		}
	}
	switch b.kind {
	case "local", "s3", "gcs", "azurerm":
		return b, nil
	}
	return b, fmt.Errorf("the %s backend is not one Terrafy derives a second state for (s3, gcs, azurerm, local)", b.kind)
}

func literalString(a *hclsyntax.Attribute) (string, bool) {
	v, diags := a.Expr.Value(nil)
	if diags.HasErrors() || !v.IsKnown() || v.IsNull() {
		return "", false
	}
	switch v.Type().FriendlyName() {
	case "string":
		return v.AsString(), true
	case "bool":
		if v.True() {
			return "true", true
		}
		return "false", true
	case "number":
		return v.AsBigFloat().Text('f', -1), true
	}
	return "", false
}

// stateKeyFor derives the key of the new state from the old one: the old
// directory's name becomes the new one's where the key has it, else the
// new name goes in front of the file name.
func stateKeyFor(key, oldDir, newDir string) string {
	oldName, newName := filepath.Base(oldDir), filepath.Base(newDir)
	parts := strings.Split(key, "/")
	for i, part := range parts {
		if part == oldName {
			parts[i] = newName
			return strings.Join(parts, "/")
		}
	}
	if len(parts) == 1 {
		return newName + "/" + key
	}
	return strings.Join(parts[:len(parts)-1], "/") + "/" + newName + "/" + parts[len(parts)-1]
}

// newBackend is the backend of the new root and the settings a
// terraform_remote_state of each side needs.
func (b backendInfo) newBackend(oldDir, newDir string) backendInfo {
	nb := backendInfo{kind: b.kind, fields: map[string]string{}, partial: b.partial}
	for k, v := range b.fields {
		nb.fields[k] = v
	}
	switch b.kind {
	case "s3", "azurerm":
		if k := b.fields["key"]; k != "" {
			nb.fields["key"] = stateKeyFor(k, oldDir, newDir)
		}
	case "gcs":
		if k := b.fields["prefix"]; k != "" {
			nb.fields["prefix"] = stateKeyFor(k, oldDir, newDir)
		}
	}
	return nb
}

// remoteState renders a terraform_remote_state data source that reads the
// state of the root module in target from the module in reader.
func (b backendInfo) remoteState(name, reader, target string) string {
	var lines []string
	switch b.kind {
	case "local":
		path := "terraform.tfstate"
		if p := b.fields["path"]; p != "" {
			path = p
		}
		rel, err := filepath.Rel(reader, filepath.Join(target, path))
		if err != nil {
			rel = filepath.Join(target, path)
		}
		lines = append(lines, "    path = "+quote(filepath.ToSlash(rel)))
	default:
		keys := make([]string, 0, len(b.fields))
		for k := range b.fields {
			// Locking and encryption settings do not matter for a read.
			switch k {
			case "dynamodb_table", "use_lockfile", "encrypt", "kms_key_id":
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			lines = append(lines, fmt.Sprintf("    %s = %s", k, quote(b.fields[k])))
		}
	}
	return fmt.Sprintf("data \"terraform_remote_state\" %q {\n  backend = %q\n  config = {\n%s\n  }\n}\n", name, b.kind, strings.Join(lines, "\n"))
}

// backendBlock renders the backend block of the new root; local needs none.
func (b backendInfo) backendBlock() string {
	if b.kind == "local" {
		return ""
	}
	keys := make([]string, 0, len(b.fields))
	for k := range b.fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var body strings.Builder
	for _, k := range keys {
		v := b.fields[k]
		if v == "true" || v == "false" {
			fmt.Fprintf(&body, "    %s = %s\n", k, v)
			continue
		}
		fmt.Fprintf(&body, "    %s = %s\n", k, quote(v))
	}
	return fmt.Sprintf("  backend %q {\n%s  }\n", b.kind, body.String())
}

// render writes the files of both root modules into p.Files.
func (p *Plan) render(m *module, moved, copied, movedOutputs map[string]bool, backend backendInfo) error {
	newBackend := backend.newBackend(m.dir, p.To)
	oldName, newName := stateName(m.dir), stateName(p.To)
	toNew, toOld := map[string]Link{}, map[string]Link{}
	for _, l := range p.Links {
		root, attr := splitRef(l.Ref)
		if l.ToNew {
			toNew[root+"|"+attr] = l
		} else {
			toOld[root+"|"+attr] = l
		}
	}
	if (len(toNew) > 0 || len(toOld) > 0) && backend.partial {
		p.Notes = append(p.Notes, "the backend's settings are not all in the configuration (partial configuration): fill in the config of the terraform_remote_state data sources Terrafy wrote")
	}

	// The old root: every file without the moved blocks, references to
	// moved objects read from the new state.
	var newMain strings.Builder
	var newOutputs strings.Builder
	names := make([]string, 0, len(m.src))
	for name := range m.src {
		names = append(names, name)
	}
	sort.Strings(names)
	var movedText, copiedText, movedImportText strings.Builder
	movedImportTo := map[string]bool{}
	var localsText []string
	for _, name := range names {
		f, diags := hclwrite.ParseConfig(m.src[name], name, hcl.InitialPos)
		if diags.HasErrors() {
			return fmt.Errorf("%s: %s", name, diags.Error())
		}
		changed := false
		for _, b := range f.Body().Blocks() {
			addr := blockAddr(b)
			switch {
			case moved[addr]:
				// Inside the new root, a dependency on what stays cannot be
				// named, and a local module source is relative to the new
				// directory.
				dropDependsOn(b.Body(), func(root string) bool { return !moved[root] && isObjectAddr(root) })
				if b.Type() == "module" {
					p.relocateSource(b.Body(), m.dir)
				}
				movedText.Write(b.BuildTokens(nil).Bytes())
				movedText.WriteString("\n")
				f.Body().RemoveBlock(b)
				changed = true
				continue
			case b.Type() == "import" && importMoves(b, moved):
				movedImportText.Write(b.BuildTokens(nil).Bytes())
				movedImportText.WriteString("\n")
				if a := b.Body().GetAttribute("to"); a != nil {
					movedImportTo[strings.TrimSpace(string(a.Expr().BuildTokens(nil).Bytes()))] = true
				}
				f.Body().RemoveBlock(b)
				changed = true
				continue
			case movedOutputs[addr]:
				newOutputs.Write(b.BuildTokens(nil).Bytes())
				newOutputs.WriteString("\n")
				f.Body().RemoveBlock(b)
				changed = true
				continue
			case copied[addr] && b.Type() == "data":
				// Variables go to variables.tf, locals into one block.
				copiedText.Write(b.BuildTokens(nil).Bytes())
				copiedText.WriteString("\n")
			case b.Type() == "locals":
				for lname, a := range b.Body().Attributes() {
					if copied["local."+lname] {
						localsText = append(localsText, "  "+lname+" = "+strings.TrimSpace(string(a.Expr().BuildTokens(nil).Bytes())))
					}
				}
			}
			if dropDependsOn(b.Body(), func(root string) bool { return moved[root] }) {
				changed = true
			}
			if len(toNew) > 0 && rewriteBody(b.Body(), toNew, newName) {
				changed = true
			}
		}
		if changed {
			p.Files[filepath.Join(m.dir, name)] = hclwrite.Format(f.Bytes())
		}
	}
	sort.Strings(localsText)

	// The old root also gets the removed blocks, the read of the new
	// state, and the outputs the new root reads.
	var oldExtra strings.Builder
	oldExtra.WriteString("# Written by terrafy split: the objects below moved to " + filepath.ToSlash(relTo(m.dir, p.To)) + ".\n" +
		"# The removed blocks let this state forget them without destroying them (Terraform 1.7 or later).\n")
	for _, addr := range p.Moved {
		fmt.Fprintf(&oldExtra, "\nremoved {\n  from = %s\n\n  lifecycle {\n    destroy = false\n  }\n}\n", addr)
	}
	if len(toNew) > 0 {
		oldExtra.WriteString("\n" + newBackend.remoteState(newName, m.dir, p.To))
	}
	for _, l := range sortedLinks(toOld) {
		root, attr := splitRef(l.Ref)
		oldExtra.WriteString("\n" + outputBlock(l.Output, valueExpr(m.byKey[root], root, attr), p.sensitiveAttr(root, attr)))
	}
	p.Files[filepath.Join(m.dir, "split_"+newName+".tf")] = hclwrite.Format([]byte(oldExtra.String()))

	// The new root: settings, providers, the moved blocks and what they
	// need, outputs, the read of the old state and the imports.
	var versions, providers strings.Builder
	versions.WriteString("# Written by terrafy split from " + filepath.ToSlash(relTo(p.To, m.dir)) + ".\n")
	bb := newBackend.backendBlock()
	wrote := bb == ""
	for _, name := range names {
		f, _ := hclwrite.ParseConfig(m.src[name], name, hcl.InitialPos)
		for _, b := range f.Body().Blocks() {
			switch b.Type() {
			case "terraform":
				for _, inner := range b.Body().Blocks() {
					if inner.Type() == "backend" || inner.Type() == "cloud" {
						b.Body().RemoveBlock(inner)
					}
				}
				text := strings.TrimRight(string(b.BuildTokens(nil).Bytes()), "\n")
				if !wrote && strings.HasSuffix(text, "}") {
					text = strings.TrimSuffix(text, "}") + bb + "}"
					wrote = true
				}
				versions.WriteString(text + "\n\n")
			case "provider":
				providers.Write(b.BuildTokens(nil).Bytes())
				providers.WriteString("\n")
			}
		}
	}
	if !wrote {
		versions.WriteString("terraform {\n" + bb + "}\n")
	}
	newMain.WriteString(movedText.String())
	newMain.WriteString(copiedText.String())
	if len(localsText) > 0 {
		newMain.WriteString("locals {\n" + strings.Join(localsText, "\n") + "\n}\n")
	}
	if len(toOld) > 0 {
		newMain.WriteString("\n" + backend.remoteState(oldName, p.To, m.dir))
	}
	mainFile, diags := hclwrite.ParseConfig([]byte(newMain.String()), "main.tf", hcl.InitialPos)
	if diags.HasErrors() {
		return fmt.Errorf("the new root's main.tf: %s", diags.Error())
	}
	if len(toOld) > 0 {
		for _, b := range mainFile.Body().Blocks() {
			rewriteBody(b.Body(), toOld, oldName)
		}
	}
	for _, l := range sortedLinks(toNew) {
		root, attr := splitRef(l.Ref)
		newOutputs.WriteString("\n" + outputBlock(l.Output, valueExpr(m.byKey[root], root, attr), p.sensitiveAttr(root, attr)))
	}
	write := func(name, text string) {
		if strings.TrimSpace(text) != "" {
			p.Files[filepath.Join(p.To, name)] = hclwrite.Format([]byte(text))
		}
	}
	write("versions.tf", versions.String())
	write("providers.tf", providers.String())
	p.Files[filepath.Join(p.To, "main.tf")] = hclwrite.Format(mainFile.Bytes())
	write("outputs.tf", newOutputs.String())
	var vars strings.Builder
	for _, it := range m.items {
		if it.kind == "variable" && copied[it.addr] {
			vars.WriteString(string(blockText(m, it)) + "\n")
		}
	}
	write("variables.tf", vars.String())
	if strings.Contains(movedText.String()+copiedText.String(), "path.module") {
		p.Notes = append(p.Notes, "moved blocks use path.module: copy the files they read (templates, policies, archives) into the new root")
	}
	if len(p.Imports) > 0 || movedImportText.Len() > 0 {
		var imp strings.Builder
		imp.WriteString("# Written by terrafy split: adopt the objects the old root forgets.\n")
		if movedImportText.Len() > 0 {
			imp.WriteString("\n" + movedImportText.String())
		}
		for _, i := range p.Imports {
			if movedImportTo[i.To] {
				continue // the old root's own import block came along
			}
			if len(i.Identity) > 0 {
				keys := make([]string, 0, len(i.Identity))
				for k := range i.Identity {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				var body strings.Builder
				for _, k := range keys {
					fmt.Fprintf(&body, "    %s = %s\n", k, literal(i.Identity[k]))
				}
				fmt.Fprintf(&imp, "\nimport {\n  to = %s\n  identity = {\n%s  }\n}\n", i.To, body.String())
				continue
			}
			fmt.Fprintf(&imp, "\nimport {\n  to = %s\n  id = %s\n}\n", i.To, quote(i.ID))
		}
		write("imports.tf", imp.String())
	}
	if lock, err := os.ReadFile(filepath.Join(m.dir, ".terraform.lock.hcl")); err == nil {
		p.Files[filepath.Join(p.To, ".terraform.lock.hcl")] = lock
	}
	if tfvars := copiedVarValues(m.dir, copied); tfvars != "" {
		p.Files[filepath.Join(p.To, "terraform.tfvars")] = hclwrite.Format([]byte(tfvars))
	}
	return nil
}

func relTo(from, to string) string {
	rel, err := filepath.Rel(from, to)
	if err != nil {
		return to
	}
	return rel
}

func blockAddr(b *hclwrite.Block) string {
	l := b.Labels()
	switch {
	case b.Type() == "resource" && len(l) == 2:
		return l[0] + "." + l[1]
	case b.Type() == "data" && len(l) == 2:
		return "data." + l[0] + "." + l[1]
	case b.Type() == "module" && len(l) == 1:
		return "module." + l[0]
	case b.Type() == "variable" && len(l) == 1:
		return "var." + l[0]
	case b.Type() == "output" && len(l) == 1:
		return "output." + l[0]
	}
	return ""
}

func blockText(m *module, it *item) []byte {
	r := it.block.Range()
	return m.src[it.file][r.Start.Byte:r.End.Byte]
}

func splitRef(ref string) (root, attr string) {
	parts := strings.Split(ref, ".")
	if parts[0] == "data" && len(parts) >= 3 {
		return strings.Join(parts[:3], "."), strings.Join(parts[3:], ".")
	}
	if len(parts) >= 2 {
		return strings.Join(parts[:2], "."), strings.Join(parts[2:], ".")
	}
	return ref, ""
}

func sortedLinks(m map[string]Link) []Link {
	out := make([]Link, 0, len(m))
	for _, l := range m {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Output < out[j].Output })
	return out
}

var secretAttr = regexp.MustCompile(`(?i)password|secret|token|private_key|credential`)

// outputBlock renders an output.
func outputBlock(name, value string, sensitive bool) string {
	s := fmt.Sprintf("output %q {\n  value = %s\n", name, value)
	if sensitive {
		s += "  sensitive = true\n"
	}
	return s + "}\n"
}

// sensitiveAttr says whether an output carrying root.attr must be
// sensitive: the state marks it so, or its name says it is a secret.
func (p *Plan) sensitiveAttr(root, attr string) bool {
	return p.sensitive[root][attr] || secretAttr.MatchString(attr) || (strings.HasPrefix(root, "random_") && attr == "result")
}

// isObjectAddr reports whether an address names a resource or module call.
func isObjectAddr(addr string) bool {
	return strings.HasPrefix(addr, "module.") || (!strings.HasPrefix(addr, "data.") && !strings.HasPrefix(addr, "var.") && !strings.HasPrefix(addr, "local."))
}

// importMoves reports whether an import block adopts a moved object.
func importMoves(b *hclwrite.Block, moved map[string]bool) bool {
	a := b.Body().GetAttribute("to")
	if a == nil {
		return false
	}
	to := strings.TrimSpace(string(a.Expr().BuildTokens(nil).Bytes()))
	to = regexp.MustCompile(`\[[^\]]*\]`).ReplaceAllString(to, "")
	parts := strings.Split(to, ".")
	if len(parts) >= 2 && parts[0] == "module" {
		return moved["module."+parts[1]]
	}
	return len(parts) >= 2 && moved[parts[0]+"."+parts[1]]
}

// dropDependsOn removes the entries of depends_on that drop names: a
// dependency on an object of the other state cannot be written. It
// reports whether anything changed.
func dropDependsOn(body *hclwrite.Body, drop func(root string) bool) bool {
	a := body.GetAttribute("depends_on")
	if a == nil {
		return false
	}
	src := a.Expr().BuildTokens(nil).Bytes()
	expr, diags := hclsyntax.ParseExpression(src, "depends_on", hcl.InitialPos)
	if diags.HasErrors() {
		return false
	}
	tuple, ok := expr.(*hclsyntax.TupleConsExpr)
	if !ok {
		return false
	}
	var keep []string
	for _, e := range tuple.Exprs {
		text := strings.TrimSpace(string(src[e.Range().Start.Byte:e.Range().End.Byte]))
		root := text
		if r, ok := e.(*hclsyntax.ScopeTraversalExpr); ok {
			if ref, ok := traversalRef(r.Traversal); ok {
				root = ref.root
			}
		}
		if !drop(root) {
			keep = append(keep, text)
		}
	}
	if len(keep) == len(tuple.Exprs) {
		return false
	}
	if len(keep) == 0 {
		body.RemoveAttribute("depends_on")
	} else {
		body.SetAttributeRaw("depends_on", exprTokens("["+strings.Join(keep, ", ")+"]"))
	}
	return true
}

// relocateSource rewrites a local module source so it points at the same
// directory from the new root.
func (p *Plan) relocateSource(body *hclwrite.Body, oldDir string) {
	a := body.GetAttribute("source")
	if a == nil {
		return
	}
	expr, diags := hclsyntax.ParseExpression(a.Expr().BuildTokens(nil).Bytes(), "source", hcl.InitialPos)
	if diags.HasErrors() {
		return
	}
	v, d := expr.Value(nil)
	if d.HasErrors() || !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
		return
	}
	src := v.AsString()
	if !strings.HasPrefix(src, "./") && !strings.HasPrefix(src, "../") {
		return
	}
	rel, err := filepath.Rel(p.To, filepath.Join(oldDir, src))
	if err != nil {
		return
	}
	rel = filepath.ToSlash(rel)
	if !strings.HasPrefix(rel, "../") {
		rel = "./" + rel
	}
	body.SetAttributeValue("source", cty.StringVal(rel))
}

// valueExpr is what an output carries for a referenced attribute: one
// value, a list for count, a map for for_each.
func valueExpr(it *item, root, attr string) string {
	repeat := ""
	if it != nil {
		repeat = it.repeat
	}
	switch repeat {
	case "count":
		return root + "[*]." + attr
	case "for_each":
		return "{ for k, v in " + root + " : k => v." + attr + " }"
	}
	return root + "." + attr
}

// rewriteBody replaces references to linked objects in a body (nested
// blocks too) with reads of the other state's outputs. It reports
// whether anything changed.
func rewriteBody(body *hclwrite.Body, links map[string]Link, stateName string) bool {
	changed := false
	for name, a := range body.Attributes() {
		if name == "depends_on" {
			continue
		}
		toks := a.Expr().BuildTokens(nil)
		if out, ok := rewriteTokens(toks, links, remoteOutputs(stateName)); ok {
			body.SetAttributeRaw(name, out)
			changed = true
		}
	}
	for _, b := range body.Blocks() {
		if rewriteBody(b.Body(), links, stateName) {
			changed = true
		}
	}
	return changed
}

// remoteOutputs is where another state's outputs are read.
func remoteOutputs(stateName string) hcl.Traversal {
	return hcl.Traversal{hcl.TraverseRoot{Name: "data"}, hcl.TraverseAttr{Name: "terraform_remote_state"}, hcl.TraverseAttr{Name: stateName},
		hcl.TraverseAttr{Name: "outputs"}}
}

// rewriteTokens rewrites aws_subnet.private.id, aws_subnet.private[0].id,
// aws_subnet.private[*].id and module.net.vpc_id into reads of the outputs
// that carry them, below prefix (data.terraform_remote_state.<state>.outputs
// for another state, module.<name> for a child module), with the instance
// index kept.
func rewriteTokens(toks hclwrite.Tokens, links map[string]Link, prefix hcl.Traversal) (hclwrite.Tokens, bool) {
	var out hclwrite.Tokens
	changed := false
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Type != hclsyntax.TokenIdent || (i > 0 && toks[i-1].Type == hclsyntax.TokenDot) {
			out = append(out, t)
			continue
		}
		// root: TYPE . NAME or module . NAME
		if i+2 >= len(toks) || toks[i+1].Type != hclsyntax.TokenDot || toks[i+2].Type != hclsyntax.TokenIdent {
			out = append(out, t)
			continue
		}
		root := string(t.Bytes) + "." + string(toks[i+2].Bytes)
		j := i + 3
		var index hclwrite.Tokens
		splat := false
		if j < len(toks) && toks[j].Type == hclsyntax.TokenOBrack {
			depth, k := 0, j
			for ; k < len(toks); k++ {
				if toks[k].Type == hclsyntax.TokenOBrack {
					depth++
				}
				if toks[k].Type == hclsyntax.TokenCBrack {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			if k >= len(toks) {
				out = append(out, t)
				continue
			}
			index = toks[j : k+1]
			splat = len(index) == 3 && index[1].Type == hclsyntax.TokenStar
			j = k + 1
		} else if j+1 < len(toks) && toks[j].Type == hclsyntax.TokenDot && toks[j+1].Type == hclsyntax.TokenStar {
			splat = true // the legacy .* splat
			j += 2
		}
		if j+1 >= len(toks) || toks[j].Type != hclsyntax.TokenDot || toks[j+1].Type != hclsyntax.TokenIdent {
			out = append(out, t)
			continue
		}
		attr := string(toks[j+1].Bytes)
		l, ok := links[root+"|"+attr]
		if !ok {
			out = append(out, t)
			continue
		}
		repl := hclwrite.TokensForTraversal(append(append(hcl.Traversal{}, prefix...), hcl.TraverseAttr{Name: l.Output}))
		repl[0].SpacesBefore = t.SpacesBefore
		out = append(out, repl...)
		if index != nil && !splat {
			out = append(out, index...)
		}
		i = j + 1
		changed = true
	}
	return out, changed
}

// copiedVarValues returns the entries of terraform.tfvars and
// *.auto.tfvars for the variables the new root gets.
func copiedVarValues(dir string, copied map[string]bool) string {
	var files []string
	if _, err := os.Stat(filepath.Join(dir, "terraform.tfvars")); err == nil {
		files = append(files, filepath.Join(dir, "terraform.tfvars"))
	}
	auto, _ := filepath.Glob(filepath.Join(dir, "*.auto.tfvars"))
	sort.Strings(auto)
	files = append(files, auto...)
	values := map[string]string{}
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		f, diags := hclsyntax.ParseConfig(src, filepath.Base(path), hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		for name, a := range f.Body.(*hclsyntax.Body).Attributes {
			if copied["var."+name] {
				r := a.Expr.Range()
				values[name] = string(src[r.Start.Byte:r.End.Byte])
			}
		}
	}
	if len(values) == 0 {
		return ""
	}
	names := make([]string, 0, len(values))
	for n := range values {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("# Written by terrafy split: the values of the variables the moved blocks use.\n")
	for _, n := range names {
		fmt.Fprintf(&b, "%s = %s\n", n, values[n])
	}
	return b.String()
}
