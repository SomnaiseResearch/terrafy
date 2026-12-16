package split

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
)

// ExtractOptions say which blocks of a module go into a new child module.
type ExtractOptions struct {
	// Dir is the module to extract from.
	Dir string
	// Move are patterns of resources and module calls to extract
	// (aws_s3_bucket.logs, module.network, aws_sqs_queue.*).
	Move []string
	// To is the directory of the new module.
	To string
	// Name is the module call's name; default the directory's name.
	Name string
}

// Extraction is what extracting a module does.
type Extraction struct {
	Dir  string `json:"dir"`
	To   string `json:"to"`
	Name string `json:"name"`
	// Moved are the resources and module calls that move, each with a
	// moved block from its old address.
	Moved []string `json:"moved"`
	// Along are data sources and locals only the moved blocks use: they
	// move too.
	Along []string `json:"along,omitempty"`
	// Inputs are the module's variables and what the call passes.
	Inputs []Pass `json:"inputs,omitempty"`
	// Outputs are the module's outputs the calling module now reads.
	Outputs []Pass `json:"outputs,omitempty"`
	// Problems stop the extraction.
	Problems []string `json:"problems,omitempty"`
	// Notes are for the person who applies it.
	Notes []string `json:"notes,omitempty"`
	// Files are the files to write, by absolute path; nil removes a file.
	Files map[string][]byte `json:"-"`
}

// Pass is one value that crosses the module boundary.
type Pass struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Extract plans moving blocks of a module into a new child module that
// the module calls, with moved blocks so no object is destroyed: what the
// moved blocks read from the rest becomes inputs, what the rest reads
// from them outputs.
func Extract(o ExtractOptions) (*Extraction, error) {
	dir, err := filepath.Abs(o.Dir)
	if err != nil {
		return nil, err
	}
	to, err := filepath.Abs(o.To)
	if err != nil {
		return nil, err
	}
	x := &Extraction{Dir: dir, To: to, Files: map[string][]byte{}}
	x.Name = o.Name
	if x.Name == "" {
		x.Name = stateName(to)
	}
	if !hclsyntax.ValidIdentifier(x.Name) {
		return nil, fmt.Errorf("%q is not a valid module name", x.Name)
	}
	if rel, err := filepath.Rel(dir, to); err != nil || rel == "." {
		return nil, fmt.Errorf("the new module needs its own directory")
	}
	if entries, err := os.ReadDir(to); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tf") {
				x.Problems = append(x.Problems, fmt.Sprintf("%s already has Terraform files; the new module needs an empty or new directory", to))
				break
			}
		}
	}
	if len(o.Move) == 0 {
		return nil, fmt.Errorf("name what moves: resources or module calls, globs allowed")
	}
	m, err := parseModule(dir)
	if err != nil {
		return nil, err
	}
	if m.byKey["module."+x.Name] != nil {
		x.Problems = append(x.Problems, fmt.Sprintf("the module already has a module call named %s: choose another name", x.Name))
	}
	moved := map[string]bool{}
	for _, it := range m.items {
		if (it.kind == "resource" || it.kind == "module") && matches(o.Move, it.addr) {
			moved[it.addr] = true
			x.Moved = append(x.Moved, it.addr)
		}
	}
	for _, pat := range o.Move {
		if !anyMatch(pat, x.Moved) {
			x.Problems = append(x.Problems, fmt.Sprintf("%q matches no resource or module call of %s", pat, filepath.Base(dir)))
		}
	}
	if len(x.Moved) == 0 {
		return x, nil
	}
	sort.Strings(x.Moved)

	// Who reads what, to find the data sources and locals only the moved
	// side uses: they move along.
	readers := map[string][]*item{}
	for _, it := range m.items {
		for _, r := range it.refs {
			readers[r.root] = append(readers[r.root], it)
		}
	}
	inside := func(it *item) bool { return moved[it.addr] }
	along := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, it := range m.items {
			if (it.kind != "data" && it.kind != "local") || along[it.addr] || len(readers[it.addr]) == 0 {
				continue
			}
			only := true
			for _, r := range readers[it.addr] {
				if !inside(r) && !along[r.addr] {
					only = false
					break
				}
			}
			if only {
				along[it.addr] = true
				changed = true
			}
		}
	}
	for a := range along {
		x.Along = append(x.Along, a)
	}
	sort.Strings(x.Along)
	isInside := func(it *item) bool { return moved[it.addr] || along[it.addr] }

	// What the inside reads from the rest becomes inputs, passed whole:
	// var.x by name, objects, locals and data sources as one value.
	inputs := map[string]string{}  // root -> variable name
	declared := map[string]*item{} // variable name -> root variable copied
	names := map[string]bool{}
	for _, it := range m.items {
		if it.kind == "variable" {
			names[strings.TrimPrefix(it.addr, "var.")] = true
		}
	}
	inputName := func(root string) string {
		if strings.HasPrefix(root, "var.") {
			return strings.TrimPrefix(root, "var.")
		}
		n := strings.ReplaceAll(root, ".", "_")
		if strings.HasPrefix(root, "local.") {
			n = strings.TrimPrefix(root, "local.")
			if names[n] {
				n = "local_" + n
			}
		}
		return outputName(n, "")
	}
	for _, it := range m.items {
		if !isInside(it) {
			continue
		}
		for _, r := range it.refs {
			dep := m.byKey[r.root]
			if dep == nil || isInside(dep) {
				continue
			}
			if r.inTrigger {
				x.Problems = append(x.Problems, fmt.Sprintf("%s is replaced when %s changes (replace_triggered_by), which stays; a trigger can only name objects of its own module", labelOf(it), r.root))
				continue
			}
			if r.inDependsOn {
				continue // the module call depends on it instead
			}
			if _, done := inputs[r.root]; done {
				continue
			}
			inputs[r.root] = inputName(r.root)
			if dep.kind == "variable" {
				declared[inputs[r.root]] = dep
			}
		}
	}

	// What the rest reads from the inside becomes outputs: one per
	// attribute, a list for count and a map for for_each, as split does.
	outputs := map[string]Link{} // root|attr -> output
	var dependsOnModule []string
	for _, it := range m.items {
		if isInside(it) || it.kind == "variable" {
			continue
		}
		if it.kind == "other" && it.block != nil && (it.block.Type == "moved" || it.block.Type == "removed" || it.block.Type == "import") {
			continue
		}
		for _, r := range it.refs {
			dep := m.byKey[r.root]
			if dep == nil || !isInside(dep) {
				continue
			}
			if r.inTrigger {
				x.Problems = append(x.Problems, fmt.Sprintf("%s is replaced when %s changes (replace_triggered_by), which moves into the module; a trigger can only name objects of its own module", labelOf(it), r.root))
				continue
			}
			if r.inDependsOn {
				dependsOnModule = append(dependsOnModule, labelOf(it))
				continue
			}
			if r.attr == "" {
				x.Problems = append(x.Problems, fmt.Sprintf("%s uses all of %s, which moves; reference its attributes so they can become outputs of the module, or move %s too", labelOf(it), r.root, labelOf(it)))
				continue
			}
			key := r.root + "|" + r.attr
			if _, ok := outputs[key]; !ok {
				outputs[key] = Link{Ref: r.root + suffix(r.attr), Output: outputName(r.root, r.attr)}
			}
		}
	}
	if len(dependsOnModule) > 0 {
		sort.Strings(dependsOnModule)
		x.Notes = append(x.Notes, fmt.Sprintf("%s depended on objects that move; they depend on module.%s now, which waits for the whole module", strings.Join(dedupe(dependsOnModule), ", "), x.Name))
	}
	for root, name := range inputs {
		value := root
		x.Inputs = append(x.Inputs, Pass{Name: name, Value: value})
	}
	sort.Slice(x.Inputs, func(i, j int) bool { return x.Inputs[i].Name < x.Inputs[j].Name })
	for _, l := range outputs {
		root, attr := splitRef(l.Ref)
		x.Outputs = append(x.Outputs, Pass{Name: l.Output, Value: valueExpr(m.byKey[root], root, attr)})
	}
	sort.Slice(x.Outputs, func(i, j int) bool { return x.Outputs[i].Name < x.Outputs[j].Name })
	for _, it := range m.items {
		if !isInside(it) || it.block == nil {
			continue
		}
		if bytes.Contains(blockText(m, it), []byte("path.module")) {
			x.Notes = append(x.Notes, fmt.Sprintf("%s reads files through path.module; in the new module that would be the module's directory, so it reads path.root, the calling module's directory, as before", labelOf(it)))
		}
	}
	if len(x.Problems) > 0 {
		return x, nil
	}
	if err := x.render(m, moved, along, inputs, declared, outputs); err != nil {
		return nil, err
	}
	return x, nil
}

// render writes the new module and rewrites the calling module.
func (x *Extraction) render(m *module, moved, along map[string]bool, inputs map[string]string, declared map[string]*item, outputs map[string]Link) error {
	isInside := func(addr string) bool { return moved[addr] || along[addr] }
	// The new module: the moved blocks with what stays read through
	// variables.
	var mainTF bytes.Buffer
	var localsTF bytes.Buffer
	aliases := map[string]map[string]bool{} // provider local name -> aliases the blocks use
	// The blocks keep the order they had in the calling module.
	ordered := append([]*item(nil), m.items...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].file != ordered[j].file {
			return ordered[i].file < ordered[j].file
		}
		return startByte(ordered[i]) < startByte(ordered[j])
	})
	for _, it := range ordered {
		if !isInside(it.addr) {
			continue
		}
		if it.kind == "local" {
			r := it.attr.SrcRange
			text := string(m.src[it.file][r.Start.Byte:r.End.Byte])
			fmt.Fprintf(&localsTF, "  %s\n", rewriteInside(text, inputs))
			continue
		}
		text := rewriteInside(string(blockText(m, it)), inputs)
		text = strings.ReplaceAll(text, "path.module", "path.root")
		mainTF.WriteString(text + "\n\n")
		for local, alias := range providerAliases(it.block) {
			if aliases[local] == nil {
				aliases[local] = map[string]bool{}
			}
			aliases[local][alias] = true
		}
	}
	var mod bytes.Buffer
	mod.WriteString(x.versionsBlock(m, aliases))
	if localsTF.Len() > 0 {
		mod.WriteString("locals {\n" + localsTF.String() + "}\n\n")
	}
	mod.Write(bytes.TrimRight(mainTF.Bytes(), "\n"))
	mod.WriteString("\n")
	x.Files[filepath.Join(x.To, "main.tf")] = hclwrite.Format(mod.Bytes())

	var vars bytes.Buffer
	for _, in := range x.Inputs {
		if v := declared[in.Name]; v != nil {
			vars.Write(blockText(m, v))
			vars.WriteString("\n\n")
			continue
		}
		fmt.Fprintf(&vars, "variable %q {\n  description = %q\n  type        = any\n}\n\n", in.Name, in.Value+" of the calling module")
	}
	if vars.Len() > 0 {
		x.Files[filepath.Join(x.To, "variables.tf")] = hclwrite.Format(bytes.TrimRight(vars.Bytes(), "\n"))
	}
	var outs bytes.Buffer
	for _, o := range x.Outputs {
		fmt.Fprintf(&outs, "output %q {\n  value = %s\n}\n\n", o.Name, o.Value)
	}
	if outs.Len() > 0 {
		x.Files[filepath.Join(x.To, "outputs.tf")] = hclwrite.Format(bytes.TrimRight(outs.Bytes(), "\n"))
	}

	// The calling module: the moved blocks go, the call and the moved
	// blocks come, references to the module's objects read its outputs.
	files := map[string]*hclwrite.File{}
	for name, src := range m.src {
		f, diags := hclwrite.ParseConfig(src, name, hcl.InitialPos)
		if diags.HasErrors() {
			return fmt.Errorf("%s: %s", name, diags.Error())
		}
		files[name] = f
	}
	links := map[string]Link{}
	for k, l := range outputs {
		links[k] = l
	}
	for name, f := range files {
		body := f.Body()
		for _, b := range body.Blocks() {
			addr := blockAddr(b)
			switch {
			case addr != "" && isInside(addr):
				body.RemoveBlock(b)
				continue
			case b.Type() == "locals":
				for lname := range b.Body().Attributes() {
					if along["local."+lname] {
						b.Body().RemoveAttribute(lname)
					}
				}
				if len(b.Body().Attributes()) == 0 && len(b.Body().Blocks()) == 0 {
					body.RemoveBlock(b)
					continue
				}
			case b.Type() == "moved" || b.Type() == "removed":
				continue
			case b.Type() == "import":
				// An import into a moved resource imports into the module.
				if t := b.Body().GetAttribute("to"); t != nil {
					target := strings.TrimSpace(string(t.Expr().BuildTokens(nil).Bytes()))
					if moved[rootOf(target)] {
						if tr, diags := hclsyntax.ParseTraversalAbs([]byte("module."+x.Name+"."+target), "", hcl.InitialPos); !diags.HasErrors() {
							b.Body().SetAttributeTraversal("to", tr)
						}
					}
				}
				continue
			}
			rewriteOutside(b.Body(), links, x.Name, isInside)
		}
		out := blankRuns.ReplaceAll(hclwrite.Format(f.Bytes()), []byte("\n\n"))
		path := filepath.Join(m.dir, name)
		if len(bytes.TrimSpace(out)) == 0 {
			x.Files[path] = nil
		} else if !bytes.Equal(out, m.src[name]) {
			x.Files[path] = out
		}
	}
	var call bytes.Buffer
	rel, err := filepath.Rel(m.dir, x.To)
	if err != nil {
		return err
	}
	source := filepath.ToSlash(rel)
	if !strings.HasPrefix(source, "../") {
		source = "./" + source
	}
	fmt.Fprintf(&call, "module %q {\n  source = %q\n", x.Name, source)
	if len(aliases) > 0 {
		var pairs []string
		for local, as := range aliases {
			for a := range as {
				pairs = append(pairs, fmt.Sprintf("    %s.%s = %s.%s", local, a, local, a))
			}
		}
		sort.Strings(pairs)
		call.WriteString("\n  providers = {\n" + strings.Join(pairs, "\n") + "\n  }\n")
	}
	if len(x.Inputs) > 0 {
		call.WriteString("\n")
		for _, in := range x.Inputs {
			fmt.Fprintf(&call, "  %s = %s\n", in.Name, in.Value)
		}
	}
	call.WriteString("}\n")
	for _, addr := range x.Moved {
		fmt.Fprintf(&call, "\nmoved {\n  from = %s\n  to   = module.%s.%s\n}\n", addr, x.Name, addr)
	}
	callFile := filepath.Join(m.dir, x.Name+".tf")
	if _, taken := m.src[x.Name+".tf"]; taken {
		callFile = filepath.Join(m.dir, "module_"+x.Name+".tf")
	}
	x.Files[callFile] = hclwrite.Format(call.Bytes())
	return nil
}

// versionsBlock gives the new module the required_providers entries of
// the providers its blocks use, with the aliases it receives.
func (x *Extraction) versionsBlock(m *module, aliases map[string]map[string]bool) string {
	used := map[string]bool{}
	for _, addr := range x.Moved {
		it := m.byKey[addr]
		if it == nil {
			continue
		}
		if it.kind == "resource" {
			used[strings.SplitN(it.block.Labels[0], "_", 2)[0]] = true
		}
	}
	for _, a := range x.Along {
		if it := m.byKey[a]; it != nil && it.kind == "data" {
			used[strings.SplitN(it.block.Labels[0], "_", 2)[0]] = true
		}
	}
	for local := range aliases {
		used[local] = true
	}
	entries := map[string]string{}
	for _, it := range m.items {
		if it.kind != "terraform" {
			continue
		}
		for _, b := range it.block.Body.Blocks {
			if b.Type != "required_providers" {
				continue
			}
			for name, a := range b.Body.Attributes {
				if !used[name] {
					continue
				}
				r := a.Expr.Range()
				entries[name] = string(m.src[it.file][r.Start.Byte:r.End.Byte])
			}
		}
	}
	if len(entries) == 0 {
		return ""
	}
	var names []string
	for n := range entries {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("terraform {\n  required_providers {\n")
	for _, n := range names {
		value := entries[n]
		if as := aliases[n]; len(as) > 0 {
			var list []string
			for a := range as {
				list = append(list, n+"."+a)
			}
			sort.Strings(list)
			value = strings.TrimSuffix(strings.TrimSpace(value), "}") + "  configuration_aliases = [" + strings.Join(list, ", ") + "]\n    }"
		}
		fmt.Fprintf(&b, "    %s = %s\n", n, value)
	}
	b.WriteString("  }\n}\n\n")
	return b.String()
}

// providerAliases reads the aliased providers a block uses: provider =
// aws.west, or providers = { aws = aws.west } on a module call.
func providerAliases(b *hclsyntax.Block) map[string]string {
	out := map[string]string{}
	add := func(expr hclsyntax.Expression) {
		if t, ok := expr.(*hclsyntax.ScopeTraversalExpr); ok && len(t.Traversal) == 2 {
			if a, ok := t.Traversal[1].(hcl.TraverseAttr); ok {
				out[t.Traversal.RootName()] = a.Name
			}
		}
	}
	if a := b.Body.Attributes["provider"]; a != nil {
		add(a.Expr)
	}
	if a := b.Body.Attributes["providers"]; a != nil {
		if obj, ok := a.Expr.(*hclsyntax.ObjectConsExpr); ok {
			for _, item := range obj.Items {
				add(item.ValueExpr)
			}
		}
	}
	return out
}

// rewriteInside rewrites a moved block's references to what stays into
// reads of the module's variables, keeping index and attribute:
// aws_vpc.main.id becomes var.aws_vpc_main.id, local.tags var.tags.
func rewriteInside(text string, inputs map[string]string) string {
	if len(inputs) == 0 {
		return text
	}
	toks, diags := hclsyntax.LexConfig([]byte(text), "", hcl.InitialPos)
	if diags.HasErrors() {
		return text
	}
	var out strings.Builder
	last := 0
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Type != hclsyntax.TokenIdent || (i > 0 && toks[i-1].Type == hclsyntax.TokenDot) {
			continue
		}
		parts, end := refParts(toks, i)
		if len(parts) < 2 {
			continue
		}
		root := strings.Join(parts, ".")
		name, ok := inputs[root]
		if !ok {
			continue
		}
		out.WriteString(text[last:t.Range.Start.Byte])
		out.WriteString("var." + name)
		last = toks[end].Range.End.Byte
		i = end
	}
	out.WriteString(text[last:])
	return out.String()
}

// refParts reads the root of a reference at toks[i]: TYPE.NAME,
// data.TYPE.NAME, module.NAME, var.NAME or local.NAME; end is the index of
// its last token.
func refParts(toks hclsyntax.Tokens, i int) ([]string, int) {
	want := 2
	switch string(toks[i].Bytes) {
	case "data":
		want = 3
	case "path", "terraform", "count", "each", "self":
		return nil, i
	}
	parts := []string{string(toks[i].Bytes)}
	j := i
	for len(parts) < want {
		if j+2 >= len(toks) || toks[j+1].Type != hclsyntax.TokenDot || toks[j+2].Type != hclsyntax.TokenIdent {
			return nil, i
		}
		parts = append(parts, string(toks[j+2].Bytes))
		j += 2
	}
	if want == 2 && parts[0] != "module" && parts[0] != "var" && parts[0] != "local" && !strings.Contains(parts[0], "_") {
		return nil, i
	}
	return parts, j
}

// rewriteOutside rewrites a block of the calling module that reads moved
// objects: attributes through the module's outputs, depends_on entries
// to the module.
func rewriteOutside(body *hclwrite.Body, links map[string]Link, name string, isInside func(string) bool) {
	for attrName, a := range body.Attributes() {
		toks := a.Expr().BuildTokens(nil)
		if attrName == "depends_on" {
			if out, ok := rewriteDependsOn(toks, name, isInside); ok {
				body.SetAttributeRaw(attrName, out)
			}
			continue
		}
		if out, ok := rewriteToModule(toks, links, name); ok {
			body.SetAttributeRaw(attrName, out)
		}
	}
	for _, b := range body.Blocks() {
		rewriteOutside(b.Body(), links, name, isInside)
	}
}

// rewriteToModule rewrites aws_subnet.private.id, aws_subnet.private[0].id
// and module.net.vpc_id into reads of the module's outputs, keeping the
// instance index.
func rewriteToModule(toks hclwrite.Tokens, links map[string]Link, name string) (hclwrite.Tokens, bool) {
	return rewriteTokens(toks, links, hcl.Traversal{hcl.TraverseRoot{Name: "module"}, hcl.TraverseAttr{Name: name}})
}

// rewriteDependsOn replaces the moved objects in a depends_on list with
// the module, once.
func rewriteDependsOn(toks hclwrite.Tokens, name string, isInside func(string) bool) (hclwrite.Tokens, bool) {
	text := string(toks.Bytes())
	expr, diags := hclsyntax.ParseExpression([]byte(text), "", hcl.InitialPos)
	if diags.HasErrors() {
		return toks, false
	}
	tuple, ok := expr.(*hclsyntax.TupleConsExpr)
	if !ok {
		return toks, false
	}
	var items []string
	changed, added := false, false
	for _, e := range tuple.Exprs {
		r := e.Range()
		item := strings.TrimSpace(text[r.Start.Byte:r.End.Byte])
		root := rootOf(item)
		if isInside(root) {
			changed = true
			if !added {
				items = append(items, "module."+name)
				added = true
			}
			continue
		}
		if item == "module."+name {
			if added {
				continue
			}
			added = true
		}
		items = append(items, item)
	}
	if !changed {
		return toks, false
	}
	var elems []hclwrite.Tokens
	for _, item := range items {
		tr, diags := hclsyntax.ParseTraversalAbs([]byte(item), "", hcl.InitialPos)
		if diags.HasErrors() {
			return toks, false
		}
		elems = append(elems, hclwrite.TokensForTraversal(tr))
	}
	return hclwrite.TokensForTuple(elems), true
}

// rootOf reads the object an address names: aws_s3_bucket.logs[0] gives
// aws_s3_bucket.logs, module.net.x module.net.
func rootOf(ref string) string {
	parts := addressParts(ref)
	switch {
	case len(parts) >= 3 && parts[0] == "data":
		return strings.Join(parts[:3], ".")
	case len(parts) >= 2:
		return strings.Join(parts[:2], ".")
	}
	return ref
}

func addressParts(ref string) []string {
	var parts []string
	for _, p := range strings.Split(ref, ".") {
		if i := strings.IndexByte(p, '['); i >= 0 {
			p = p[:i]
		}
		parts = append(parts, p)
	}
	return parts
}

// blankRuns are the empty lines removed blocks leave behind.
var blankRuns = regexp.MustCompile(`\n{3,}`)

func startByte(it *item) int {
	if it.attr != nil {
		return it.attr.SrcRange.Start.Byte
	}
	if it.block != nil {
		return it.block.Range().Start.Byte
	}
	return 0
}

func dedupe(list []string) []string {
	var out []string
	for i, s := range list {
		if i == 0 || s != list[i-1] {
			out = append(out, s)
		}
	}
	return out
}
