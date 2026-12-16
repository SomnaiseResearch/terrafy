// Package split moves resources and module calls of a root module into a
// new root module, so a big state becomes two smaller ones: the moved
// blocks with the data sources, locals and variables they use, outputs and
// terraform_remote_state reads for the references between the two, removed
// blocks that let the old state forget the moved objects without
// destroying them, and import blocks (with resource identities from the
// state where the provider records them) that adopt them in the new one.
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
	"github.com/zclconf/go-cty/cty"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// Options say what moves where.
type Options struct {
	// Dir is the root module to split.
	Dir string
	// Move are patterns of resources and module calls to move
	// (aws_s3_bucket.logs, module.network, aws_sqs_queue.*).
	Move []string
	// To is the directory of the new root module.
	To string
	// State is a state file (format 4, as terraform state pull prints it)
	// that names the instances to import; default the module's local
	// terraform.tfstate.
	State string
}

// Plan is what a split does.
type Plan struct {
	Dir string `json:"dir"`
	To  string `json:"to"`
	// Moved are the resources and module calls that move.
	Moved []string `json:"moved"`
	// Copied are data sources, locals and variables the moved blocks use,
	// written into the new root too.
	Copied []string `json:"copied,omitempty"`
	// Links are references between the two root modules: outputs on one
	// side, terraform_remote_state reads on the other.
	Links []Link `json:"links,omitempty"`
	// MovedOutputs are outputs of the old root that only read moved
	// objects: they move along.
	MovedOutputs []string `json:"moved_outputs,omitempty"`
	// Imports adopt the moved objects in the new root.
	Imports []Import `json:"imports,omitempty"`
	// Problems stop the split.
	Problems []string `json:"problems,omitempty"`
	// Notes are for the person applying it.
	Notes []string `json:"notes,omitempty"`
	// Files are the files to write, by absolute path; nil removes a file.
	Files map[string][]byte `json:"-"`
	// StateFile is the state the imports came from, empty without one.
	StateFile string `json:"state_file,omitempty"`

	// movedImports are import blocks of the old root for moved objects:
	// they move to the new root.
	movedImports []*item
	// sensitive names, per object, the attributes the state marks
	// sensitive: outputs that carry them must be sensitive too.
	sensitive map[string]map[string]bool
}

// Link is one value one root module reads from the other's state.
type Link struct {
	// ToNew is true when the old root reads the new one.
	ToNew bool `json:"to_new"`
	// Ref is the referenced value: aws_subnet.private.id, module.net.vpc_id.
	Ref string `json:"ref"`
	// Output is the output that carries it.
	Output string `json:"output"`
	// By lists the blocks that read it.
	By []string `json:"by"`
}

// Import adopts one moved object in the new root.
type Import struct {
	To       string         `json:"to"`
	ID       string         `json:"id,omitempty"`
	Identity map[string]any `json:"identity,omitempty"`
}

// item is a top-level block of the module, or one local value.
type item struct {
	kind   string // resource, data, module, variable, local, output, provider, terraform, other
	addr   string // aws_s3_bucket.logs, data.aws_ami.x, module.net, var.x, local.y, output.z
	file   string
	block  *hclsyntax.Block
	attr   *hclsyntax.Attribute // a local value
	refs   []ref
	repeat string // count, for_each or ""
}

// ref is one reference from an item to an object of the module.
type ref struct {
	root        string // aws_subnet.private, module.net, data.x.y, var.v, local.l
	attr        string // the attribute after the object and its index: id, vpc_id; "" for the whole object
	splat       bool
	inDependsOn bool
	// inTrigger is a reference in lifecycle.replace_triggered_by, which
	// can only name objects of the same state.
	inTrigger bool
}

// module is the parsed root module.
type module struct {
	dir   string
	items []*item
	byKey map[string]*item
	src   map[string][]byte // file name -> source
}

func parseModule(dir string) (*module, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	m := &module{dir: dir, byKey: map[string]*item{}, src: map[string][]byte{}}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tf") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		f, diags := hclsyntax.ParseConfig(src, e.Name(), hcl.InitialPos)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s: %s", e.Name(), diags.Error())
		}
		m.src[e.Name()] = src
		for _, b := range f.Body.(*hclsyntax.Body).Blocks {
			it := &item{kind: "other", file: e.Name(), block: b}
			switch {
			case b.Type == "resource" && len(b.Labels) == 2:
				it.kind, it.addr = "resource", b.Labels[0]+"."+b.Labels[1]
			case b.Type == "data" && len(b.Labels) == 2:
				it.kind, it.addr = "data", "data."+b.Labels[0]+"."+b.Labels[1]
			case b.Type == "module" && len(b.Labels) == 1:
				it.kind, it.addr = "module", "module."+b.Labels[0]
			case b.Type == "variable" && len(b.Labels) == 1:
				it.kind, it.addr = "variable", "var."+b.Labels[0]
			case b.Type == "output" && len(b.Labels) == 1:
				it.kind, it.addr = "output", "output."+b.Labels[0]
			case b.Type == "provider":
				it.kind = "provider"
			case b.Type == "terraform":
				it.kind = "terraform"
			case b.Type == "locals":
				for name, a := range b.Body.Attributes {
					l := &item{kind: "local", addr: "local." + name, file: e.Name(), block: b, attr: a, refs: refsOf(a.Expr, false)}
					m.items = append(m.items, l)
					m.byKey[l.addr] = l
				}
				continue
			}
			if b.Body.Attributes["count"] != nil {
				it.repeat = "count"
			}
			if b.Body.Attributes["for_each"] != nil {
				it.repeat = "for_each"
			}
			it.refs = blockRefs(b.Body)
			m.items = append(m.items, it)
			if it.addr != "" {
				m.byKey[it.addr] = it
			}
		}
	}
	sort.SliceStable(m.items, func(i, j int) bool { return m.items[i].addr < m.items[j].addr })
	return m, nil
}

// blockRefs collects the references of a body, nested blocks included.
func blockRefs(body *hclsyntax.Body) []ref {
	var out []ref
	for name, a := range body.Attributes {
		out = append(out, refsOf(a.Expr, name == "depends_on")...)
	}
	for _, b := range body.Blocks {
		inner := blockRefs(b.Body)
		if b.Type == "lifecycle" {
			if a := b.Body.Attributes["replace_triggered_by"]; a != nil {
				for _, r := range refsOf(a.Expr, false) {
					for i := range inner {
						if inner[i].root == r.root && inner[i].attr == r.attr {
							inner[i].inTrigger = true
						}
					}
				}
			}
		}
		out = append(out, inner...)
	}
	return out
}

// refsOf reads the references of an expression.
func refsOf(expr hclsyntax.Expression, dependsOn bool) []ref {
	var out []ref
	skip := map[hclsyntax.Node]bool{}
	_ = hclsyntax.VisitAll(expr, func(n hclsyntax.Node) hcl.Diagnostics {
		if skip[n] {
			return nil
		}
		switch e := n.(type) {
		case *hclsyntax.RelativeTraversalExpr:
			// aws_subnet.private[count.index].id: an index that is not a
			// literal makes the object an IndexExpr, with the attribute in
			// the traversal that follows.
			if idx, ok := e.Source.(*hclsyntax.IndexExpr); ok {
				if src, ok := idx.Collection.(*hclsyntax.ScopeTraversalExpr); ok {
					if r, ok := traversalRef(src.Traversal); ok && r.attr == "" {
						for _, step := range e.Traversal {
							if a, ok := step.(hcl.TraverseAttr); ok {
								r.attr = a.Name
								break
							}
						}
						r.inDependsOn = dependsOn
						skip[src] = true
						out = append(out, r)
					}
				}
			}
		case *hclsyntax.SplatExpr:
			if src, ok := e.Source.(*hclsyntax.ScopeTraversalExpr); ok {
				if r, ok := traversalRef(src.Traversal); ok && r.attr == "" {
					r.splat = true
					if rel, ok := e.Each.(*hclsyntax.RelativeTraversalExpr); ok && len(rel.Traversal) > 0 {
						if a, ok := rel.Traversal[0].(hcl.TraverseAttr); ok {
							r.attr = a.Name
						}
					}
					skip[src] = true
					out = append(out, r)
				}
			}
		case *hclsyntax.ScopeTraversalExpr:
			if r, ok := traversalRef(e.Traversal); ok {
				r.inDependsOn = dependsOn
				out = append(out, r)
			}
		}
		return nil
	})
	return out
}

// traversalRef reads what a traversal refers to.
func traversalRef(t hcl.Traversal) (ref, bool) {
	var names []string
	var after []hcl.Traverser
	for i, step := range t {
		switch s := step.(type) {
		case hcl.TraverseRoot:
			names = append(names, s.Name)
		case hcl.TraverseAttr:
			names = append(names, s.Name)
		default:
			after = t[i:]
		}
		if after != nil {
			break
		}
	}
	if len(names) == 0 {
		return ref{}, false
	}
	attrAfter := func(n int) string {
		// The attribute after the object: names[n] when no index came
		// first, else the first attribute after the index.
		if after == nil {
			if len(names) > n {
				return names[n]
			}
			return ""
		}
		if len(names) > n {
			return names[n]
		}
		for _, s := range after[1:] {
			if a, ok := s.(hcl.TraverseAttr); ok {
				return a.Name
			}
			break
		}
		return ""
	}
	switch names[0] {
	case "var", "local":
		if len(names) < 2 {
			return ref{}, false
		}
		return ref{root: names[0] + "." + names[1]}, true
	case "data":
		if len(names) < 3 {
			return ref{}, false
		}
		return ref{root: "data." + names[1] + "." + names[2], attr: attrAfter(3)}, true
	case "module":
		if len(names) < 2 {
			return ref{}, false
		}
		return ref{root: "module." + names[1], attr: attrAfter(2)}, true
	case "path", "terraform", "count", "each", "self":
		return ref{}, false
	}
	if len(names) < 2 || !strings.Contains(names[0], "_") {
		return ref{}, false
	}
	return ref{root: names[0] + "." + names[1], attr: attrAfter(2)}, true
}

var nameRE = regexp.MustCompile(`[^A-Za-z0-9_]+`)

// outputName names the output that carries a referenced value.
func outputName(root, attr string) string {
	s := strings.ReplaceAll(root, ".", "_")
	if attr != "" {
		s += "_" + attr
	}
	return strings.Trim(nameRE.ReplaceAllString(s, "_"), "_")
}

// stateName names a terraform_remote_state data source after a directory.
func stateName(dir string) string {
	s := strings.Trim(nameRE.ReplaceAllString(strings.ToLower(filepath.Base(dir)), "_"), "_")
	if s == "" || (s[0] >= '0' && s[0] <= '9') {
		s = "state_" + s
	}
	return s
}

// literal renders a value from a state file as HCL.
func literal(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return quote(t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return cty.NumberFloatVal(t).AsBigFloat().Text('f', -1)
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			parts[i] = literal(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = quote(k) + " = " + literal(t[k])
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	}
	return quote(fmt.Sprint(v))
}

// quote quotes a string for HCL, template sequences escaped.
func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`, "${", "$${", "%{", "%%{")
	return `"` + r.Replace(s) + `"`
}

// matches reports whether an address matches any of the patterns.
func matches(patterns []string, addr string) bool {
	for _, p := range patterns {
		if terraform.MatchAddress(p, addr) {
			return true
		}
	}
	return false
}
