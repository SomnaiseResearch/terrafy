package terraform

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// StateRef names the state a root module writes or another one reads, as
// a URL built from the backend's settings: s3://bucket/key,
// gcs://bucket/prefix, azurerm://account/container/key, tfc://org/workspace
// or local:///abs/path. Only literal settings make a reference.
type StateRef string

// StateReader is a data source that reads another configuration's outputs:
// terraform_remote_state or tfe_outputs.
type StateReader struct {
	// Dir is the reading module's directory.
	Dir     string   `json:"dir"`
	Address string   `json:"address"`
	Ref     StateRef `json:"ref"`
	// Outputs are the output names the module reads.
	Outputs []string `json:"outputs,omitempty"`
}

// BackendRef returns the state a root module writes: its backend or cloud
// block, or the local terraform.tfstate when it has neither. ok is false
// when a setting that names the state is not literal.
func BackendRef(m *Module) (StateRef, bool) {
	var ref StateRef
	var ok, declared bool
	eachBlock(m, func(b *hclsyntax.Block, _ []byte) {
		if b.Type != "terraform" || declared {
			return
		}
		for _, inner := range b.Body.Blocks {
			backend := ""
			switch {
			case inner.Type == "backend" && len(inner.Labels) == 1:
				backend = inner.Labels[0]
			case inner.Type == "cloud":
				backend = "remote"
			default:
				continue
			}
			fields := literalFields(inner.Body)
			for _, ib := range inner.Body.Blocks {
				if ib.Type == "workspaces" {
					for k, v := range literalFields(ib.Body) {
						fields["workspaces."+k] = v
					}
				}
			}
			declared = true
			ref, ok = stateRef(backend, fields, m.Dir)
			return
		}
	})
	if !declared {
		return stateRef("local", nil, m.Dir)
	}
	return ref, ok
}

// StateReaders returns the module's terraform_remote_state and tfe_outputs
// data sources whose settings are literal, with the outputs it reads.
func StateReaders(m *Module) []StateReader {
	var out []StateReader
	used := remoteStateKeys(m.Dir)
	tfe := tfeOutputKeys(m.Dir)
	eachBlock(m, func(b *hclsyntax.Block, src []byte) {
		if b.Type != "data" || len(b.Labels) != 2 {
			return
		}
		typ, name := b.Labels[0], b.Labels[1]
		var ref StateRef
		var keys map[string]bool
		switch typ {
		case "terraform_remote_state":
			backend := literalString(b.Body.Attributes["backend"])
			fields := map[string]string{}
			if a := b.Body.Attributes["config"]; a != nil {
				fields = objectFields(a.Expr)
			}
			var ok bool
			if ref, ok = stateRef(backend, fields, m.Dir); !ok {
				return
			}
			keys = map[string]bool{}
			for k := range used[name] {
				keys[k] = true
			}
		case "tfe_outputs":
			org := literalString(b.Body.Attributes["organization"])
			ws := literalString(b.Body.Attributes["workspace"])
			if org == "" || ws == "" {
				return
			}
			ref, keys = StateRef("tfc://"+org+"/"+ws), tfe[name]
		default:
			return
		}
		r := StateReader{Dir: m.Dir, Address: "data." + typ + "." + name, Ref: ref}
		for k := range keys {
			r.Outputs = append(r.Outputs, k)
		}
		sort.Strings(r.Outputs)
		out = append(out, r)
	})
	return out
}

// ReadersOf returns the data sources in other modules of the workspace
// that read the state the module in dir writes.
func (ws *Workspace) ReadersOf(dir string) []StateReader {
	m := ws.Find(dir)
	if m == nil {
		return nil
	}
	ref, ok := BackendRef(m)
	if !ok {
		return nil
	}
	var out []StateReader
	for _, other := range ws.Modules {
		if other.Dir == m.Dir {
			continue
		}
		for _, r := range StateReaders(other) {
			if r.Ref == ref {
				out = append(out, r)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir < out[j].Dir
		}
		return out[i].Address < out[j].Address
	})
	return out
}

// stateRef builds the reference for a backend type and its settings; ok is
// false when a setting that names the state is missing or not literal.
// Only the default workspace is named.
func stateRef(backend string, f map[string]string, dir string) (StateRef, bool) {
	join := func(scheme string, parts ...string) (StateRef, bool) {
		for _, p := range parts {
			if p == "" {
				return "", false
			}
		}
		return StateRef(scheme + "://" + strings.Join(parts, "/")), true
	}
	switch backend {
	case "s3":
		return join("s3", f["bucket"], strings.TrimPrefix(f["key"], "/"))
	case "gcs":
		return join("gcs", f["bucket"], strings.Trim(f["prefix"], "/"))
	case "azurerm":
		return join("azurerm", f["storage_account_name"], f["container_name"], f["key"])
	case "remote":
		return join("tfc", f["organization"], f["workspaces.name"])
	case "local":
		p := f["path"]
		if p == "" {
			p = "terraform.tfstate"
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		return StateRef("local://" + filepath.ToSlash(filepath.Clean(p))), true
	}
	return "", false
}

// eachBlock calls f with every top-level block of the module's files.
func eachBlock(m *Module, f func(*hclsyntax.Block, []byte)) {
	for _, name := range m.Files {
		if !strings.HasSuffix(name, ".tf") {
			continue
		}
		path := name
		if !filepath.IsAbs(path) {
			path = filepath.Join(m.Dir, name)
		}
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		file, diags := hclsyntax.ParseConfig(src, name, hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		for _, b := range file.Body.(*hclsyntax.Body).Blocks {
			f(b, src)
		}
	}
}

// literalFields returns a body's attributes that are literal strings.
func literalFields(body *hclsyntax.Body) map[string]string {
	out := map[string]string{}
	for name, a := range body.Attributes {
		if v := literalString(a); v != "" {
			out[name] = v
		}
	}
	return out
}

// objectFields reads the literal strings of an object expression, one
// level of nesting as dotted keys (workspaces.name).
func objectFields(expr hclsyntax.Expression) map[string]string {
	out := map[string]string{}
	v, diags := expr.Value(nil)
	if diags.HasErrors() || !v.IsKnown() || v.IsNull() || !(v.Type().IsObjectType() || v.Type().IsMapType()) {
		return out
	}
	for k, e := range v.AsValueMap() {
		switch {
		case e.IsKnown() && !e.IsNull() && e.Type() == cty.String:
			out[k] = e.AsString()
		case e.IsKnown() && !e.IsNull() && (e.Type().IsObjectType() || e.Type().IsMapType()):
			for k2, e2 := range e.AsValueMap() {
				if e2.IsKnown() && !e2.IsNull() && e2.Type() == cty.String {
					out[k+"."+k2] = e2.AsString()
				}
			}
		}
	}
	return out
}

// tfeOutputKeys reads which outputs each tfe_outputs data source of the
// module in dir is read for: data.tfe_outputs.<name>.values.<key> or
// nonsensitive_values.<key>.
func tfeOutputKeys(dir string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tf") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		file, diags := hclsyntax.ParseConfig(src, e.Name(), hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		_ = hclsyntax.VisitAll(file.Body.(*hclsyntax.Body), func(n hclsyntax.Node) hcl.Diagnostics {
			ste, ok := n.(*hclsyntax.ScopeTraversalExpr)
			if !ok || len(ste.Traversal) < 5 {
				return nil
			}
			names := make([]string, 0, 5)
			for _, step := range ste.Traversal[:5] {
				switch s := step.(type) {
				case hcl.TraverseRoot:
					names = append(names, s.Name)
				case hcl.TraverseAttr:
					names = append(names, s.Name)
				case hcl.TraverseIndex:
					if s.Key.Type() == cty.String && s.Key.IsKnown() {
						names = append(names, s.Key.AsString())
					}
				}
			}
			if len(names) == 5 && names[0] == "data" && names[1] == "tfe_outputs" && (names[3] == "values" || names[3] == "nonsensitive_values") {
				if out[names[2]] == nil {
					out[names[2]] = map[string]bool{}
				}
				out[names[2]][names[4]] = true
			}
			return nil
		})
	}
	return out
}
