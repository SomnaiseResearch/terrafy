package split

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// RenameOptions say what to rename to what.
type RenameOptions struct {
	// Dir is the module that declares the object.
	Dir string
	// From is the object: aws_s3_bucket.logs, data.aws_ami.ubuntu,
	// module.network, var.region, local.tags or output.vpc_id.
	From string
	// To is its new name, without type or prefix: audit_logs.
	To string
	// Workspace finds the modules that call Dir, its variable files and
	// the root modules that read its state.
	Workspace *terraform.Workspace
}

// Renaming is what a rename does.
type Renaming struct {
	Kind string `json:"kind"` // resource, data, module, variable, local, output
	From string `json:"from"`
	To   string `json:"to"`
	// Moved is set when a moved block keeps the objects.
	Moved bool `json:"moved,omitempty"`
	// Changes say what changed where.
	Changes  []string `json:"changes"`
	Problems []string `json:"problems,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	// Files are the new contents, by absolute path.
	Files map[string][]byte `json:"-"`
}

// Rename renames an object of a module with every reference to it: in the
// module, in the modules that call it (inputs passed and outputs read), in
// its variable files and in the root modules that read its state; a
// resource or module call gets a moved block, so nothing is destroyed.
func Rename(o RenameOptions) (*Renaming, error) {
	dir, err := filepath.Abs(o.Dir)
	if err != nil {
		return nil, err
	}
	if !hclsyntax.ValidIdentifier(o.To) {
		return nil, fmt.Errorf("%q is not a valid name", o.To)
	}
	r := &Renaming{Files: map[string][]byte{}}
	parts := strings.Split(o.From, ".")
	var label int // which block label holds the name
	switch {
	case parts[0] == "data" && len(parts) == 3:
		r.Kind, r.To, label = "data", "data."+parts[1]+"."+o.To, 1
	case parts[0] == "module" && len(parts) == 2:
		r.Kind, r.To, label = "module", "module."+o.To, 0
	case parts[0] == "var" && len(parts) == 2:
		r.Kind, r.To, label = "variable", "var."+o.To, 0
	case parts[0] == "local" && len(parts) == 2:
		r.Kind, r.To = "local", "local."+o.To
	case parts[0] == "output" && len(parts) == 2:
		r.Kind, r.To, label = "output", "output."+o.To, 0
	case len(parts) == 2 && strings.Contains(parts[0], "_"):
		r.Kind, r.To, label = "resource", parts[0]+"."+o.To, 1
	default:
		return nil, fmt.Errorf("%q names no resource, data source, module call, variable, local or output", o.From)
	}
	r.From = o.From
	m, err := parseModule(dir)
	if err != nil {
		return nil, err
	}
	old := m.byKey[r.From]
	if old == nil {
		return nil, fmt.Errorf("%s declares no %s", filepath.Base(dir), r.From)
	}
	if m.byKey[r.To] != nil {
		r.Problems = append(r.Problems, fmt.Sprintf("%s already declares %s", filepath.Base(dir), r.To))
		return r, nil
	}

	// The module itself: the declaration and every reference.
	refs := 0
	for name, src := range m.src {
		text, n := renameRefs(string(src), r.From, r.To, movedRanges(src, name))
		refs += n
		f, diags := hclwrite.ParseConfig([]byte(text), name, hcl.InitialPos)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s: %s", name, diags.Error())
		}
		declared := false
		for _, b := range f.Body().Blocks() {
			if r.Kind == "local" && b.Type() == "locals" {
				if b.Body().RenameAttribute(strings.TrimPrefix(r.From, "local."), o.To) {
					declared = true
				}
				continue
			}
			if blockAddr(b) == r.From {
				labels := b.Labels()
				labels[label] = o.To
				b.SetLabels(labels)
				declared = true
			}
		}
		if declared && (r.Kind == "resource" || r.Kind == "module") {
			body := f.Body()
			body.AppendNewline()
			moved := body.AppendNewBlock("moved", nil)
			fromTr, _ := hclsyntax.ParseTraversalAbs([]byte(r.From), "", hcl.InitialPos)
			toTr, _ := hclsyntax.ParseTraversalAbs([]byte(r.To), "", hcl.InitialPos)
			moved.Body().SetAttributeTraversal("from", fromTr)
			moved.Body().SetAttributeTraversal("to", toTr)
			r.Moved = true
		}
		out := hclwrite.Format(f.Bytes())
		if string(out) != string(src) {
			r.Files[filepath.Join(dir, name)] = out
		}
	}
	r.Changes = append(r.Changes, fmt.Sprintf("%s: the declaration and %d reference(s)", relOrBase(o.Workspace, dir), refs))
	if r.Moved {
		r.Changes = append(r.Changes, fmt.Sprintf("%s: moved { from = %s, to = %s }", relOrBase(o.Workspace, dir), r.From, r.To))
	}

	// Beyond the module: callers, variable files and state readers.
	ws := o.Workspace
	if ws == nil {
		return r, nil
	}
	name := strings.TrimPrefix(strings.TrimPrefix(r.From, "var."), "output.")
	newName := o.To
	switch r.Kind {
	case "variable":
		for _, caller := range ws.Modules {
			for _, call := range caller.ModuleCalls {
				if !isLocalModule(call.Source) || filepath.Clean(filepath.Join(caller.Dir, call.Source)) != filepath.Clean(dir) {
					continue
				}
				if err := r.editFile(filepath.Join(caller.Dir, call.File), func(f *hclwrite.File) bool {
					changed := false
					for _, b := range f.Body().Blocks() {
						if b.Type() == "module" && len(b.Labels()) == 1 && b.Labels()[0] == call.Name && b.Body().RenameAttribute(name, newName) {
							changed = true
						}
					}
					return changed
				}); err != nil {
					return nil, err
				}
				r.Changes = append(r.Changes, fmt.Sprintf("%s: module %q passes %s", relOrBase(ws, filepath.Join(caller.Dir, call.File)), call.Name, newName))
			}
		}
		if mod := ws.Find(dir); mod != nil && mod.Root {
			for _, vf := range variableFiles(dir) {
				if strings.HasSuffix(vf, ".json") {
					r.Notes = append(r.Notes, fmt.Sprintf("%s may set %s: rename the key by hand", relOrBase(ws, vf), name))
					continue
				}
				renamed := false
				if err := r.editFile(vf, func(f *hclwrite.File) bool {
					renamed = f.Body().RenameAttribute(name, newName)
					return renamed
				}); err != nil {
					return nil, err
				}
				if renamed {
					r.Changes = append(r.Changes, fmt.Sprintf("%s: sets %s", relOrBase(ws, vf), newName))
				}
			}
			r.Notes = append(r.Notes, fmt.Sprintf("a TF_VAR_%s environment variable or -var %s=... in CI scripts must follow", name, name))
		}
	case "output":
		for _, caller := range ws.Modules {
			for _, call := range caller.ModuleCalls {
				if !isLocalModule(call.Source) || filepath.Clean(filepath.Join(caller.Dir, call.Source)) != filepath.Clean(dir) {
					continue
				}
				n, err := r.rewriteModule(caller, "module."+call.Name, name, newName)
				if err != nil {
					return nil, err
				}
				if n > 0 {
					r.Changes = append(r.Changes, fmt.Sprintf("%s: %d read(s) of module.%s.%s", relOrBase(ws, caller.Dir), n, call.Name, newName))
				}
			}
		}
		if mod := ws.Find(dir); mod != nil && mod.Root {
			for _, rd := range ws.ReadersOf(dir) {
				reader := ws.Find(rd.Dir)
				if reader == nil {
					continue
				}
				n, err := r.rewriteModule(reader, rd.Address+".outputs", name, newName)
				if err != nil {
					return nil, err
				}
				if n > 0 {
					r.Changes = append(r.Changes, fmt.Sprintf("%s: %d read(s) of %s.outputs.%s", relOrBase(ws, rd.Dir), n, rd.Address, newName))
				}
			}
			r.Notes = append(r.Notes, fmt.Sprintf("whatever reads %s outside this repository (CI jobs, scripts, other repositories' remote state) must follow; until the next apply the state still holds the old name", name))
		}
	}
	sort.Strings(r.Notes)
	return r, nil
}

// editFile applies edit to a file (or to its new content from an earlier
// edit of the same rename) and keeps the result when edit changed it.
func (r *Renaming) editFile(path string, edit func(*hclwrite.File) bool) error {
	src, ok := r.Files[path]
	if !ok {
		var err error
		if src, err = os.ReadFile(path); err != nil {
			return err
		}
	}
	f, diags := hclwrite.ParseConfig(src, filepath.Base(path), hcl.InitialPos)
	if diags.HasErrors() {
		return fmt.Errorf("%s: %s", filepath.Base(path), diags.Error())
	}
	if edit(f) {
		r.Files[path] = hclwrite.Format(f.Bytes())
	}
	return nil
}

// rewriteModule renames the attribute name read below prefix (module.net,
// data.terraform_remote_state.net.outputs) in every file of a module.
func (r *Renaming) rewriteModule(m *terraform.Module, prefix, name, newName string) (int, error) {
	total := 0
	for _, f := range m.Files {
		if !strings.HasSuffix(f, ".tf") {
			continue
		}
		path := filepath.Join(m.Dir, f)
		src, ok := r.Files[path]
		if !ok {
			var err error
			if src, err = os.ReadFile(path); err != nil {
				return 0, err
			}
		}
		text, n := renameAttrAfter(string(src), prefix, name, newName)
		if n > 0 {
			r.Files[path] = []byte(text)
			total += n
		}
	}
	return total, nil
}

// movedRanges are the byte ranges of a file's moved blocks: their
// addresses record history and stay as they are, so the old chain
// (older -> logs) leads on to the new name (logs -> audit).
func movedRanges(src []byte, name string) [][2]int {
	f, diags := hclsyntax.ParseConfig(src, name, hcl.InitialPos)
	if diags.HasErrors() {
		return nil
	}
	var out [][2]int
	for _, b := range f.Body.(*hclsyntax.Body).Blocks {
		if b.Type == "moved" {
			r := b.Range()
			out = append(out, [2]int{r.Start.Byte, r.End.Byte})
		}
	}
	return out
}

// renameRefs rewrites references whose root is from (aws_s3_bucket.logs,
// var.region) to to, keeping index and attribute, outside the skipped
// byte ranges; it returns how many.
func renameRefs(text, from, to string, skip [][2]int) (string, int) {
	toks, diags := hclsyntax.LexConfig([]byte(text), "", hcl.InitialPos)
	if diags.HasErrors() {
		return text, 0
	}
	skipped := func(at int) bool {
		for _, r := range skip {
			if at >= r[0] && at < r[1] {
				return true
			}
		}
		return false
	}
	var out strings.Builder
	last, n := 0, 0
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Type != hclsyntax.TokenIdent || (i > 0 && toks[i-1].Type == hclsyntax.TokenDot) || skipped(t.Range.Start.Byte) {
			continue
		}
		parts, end := refParts(toks, i)
		if len(parts) < 2 || strings.Join(parts, ".") != from {
			continue
		}
		out.WriteString(text[last:t.Range.Start.Byte])
		out.WriteString(to)
		last = toks[end].Range.End.Byte
		i = end
		n++
	}
	out.WriteString(text[last:])
	return out.String(), n
}

// renameAttrAfter renames name to newName where it directly follows the
// traversal prefix: module.net.vpc_id, or
// data.terraform_remote_state.net.outputs.vpc_id.
func renameAttrAfter(text, prefix, name, newName string) (string, int) {
	toks, diags := hclsyntax.LexConfig([]byte(text), "", hcl.InitialPos)
	if diags.HasErrors() {
		return text, 0
	}
	want := strings.Split(prefix, ".")
	var out strings.Builder
	last, n := 0, 0
	for i := 0; i < len(toks); i++ {
		if toks[i].Type != hclsyntax.TokenIdent || (i > 0 && toks[i-1].Type == hclsyntax.TokenDot) {
			continue
		}
		j, k := i, 0
		for k < len(want) && j < len(toks) && toks[j].Type == hclsyntax.TokenIdent && string(toks[j].Bytes) == want[k] {
			k++
			if k < len(want) {
				if j+1 >= len(toks) || toks[j+1].Type != hclsyntax.TokenDot {
					break
				}
				j += 2
			}
		}
		if k != len(want) || j+2 >= len(toks) || toks[j+1].Type != hclsyntax.TokenDot || toks[j+2].Type != hclsyntax.TokenIdent || string(toks[j+2].Bytes) != name {
			continue
		}
		attr := toks[j+2]
		out.WriteString(text[last:attr.Range.Start.Byte])
		out.WriteString(newName)
		last = attr.Range.End.Byte
		i = j + 2
		n++
	}
	out.WriteString(text[last:])
	return out.String(), n
}

// variableFiles are the variable files of a root module: terraform.tfvars,
// *.auto.tfvars and the files named after environments in it and in its
// env, envs, environments, vars, tfvars and config directories.
func variableFiles(dir string) []string {
	var out []string
	for _, sub := range []string{".", "env", "envs", "environments", "vars", "tfvars", "config"} {
		for _, pattern := range []string{"*.tfvars", "*.tfvars.json"} {
			matches, _ := filepath.Glob(filepath.Join(dir, sub, pattern))
			out = append(out, matches...)
		}
	}
	sort.Strings(out)
	return out
}

func isLocalModule(src string) bool {
	return strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../")
}

func relOrBase(ws *terraform.Workspace, path string) string {
	if ws != nil {
		if r, err := filepath.Rel(ws.Root, path); err == nil && !strings.HasPrefix(r, "..") {
			if r == "." {
				return "the root module"
			}
			return filepath.ToSlash(r)
		}
	}
	return filepath.Base(path)
}
