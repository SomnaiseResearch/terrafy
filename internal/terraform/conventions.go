package terraform

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// Conventions are the habits of a project, learned from its code: what new
// code should follow without anyone having to say so.
type Conventions struct {
	// Lines describe the conventions for the system prompt.
	Lines []string
	// TagKeys are the tag keys most tagged resources carry, with how many
	// do (TagCount of Tagged).
	TagKeys          []string
	TagCount, Tagged int
	// DefaultTagKeys are keys the AWS providers add through default_tags.
	DefaultTagKeys []string
	// NamePrefix is the start most names share ("${local.name_prefix}-"),
	// with how many do (PrefixCount of Named).
	NamePrefix         string
	PrefixCount, Named int
}

// nameAttributes are the arguments that name an object in the cloud.
var nameAttributes = []string{"name", "bucket", "identifier", "function_name", "cluster_name", "cluster_identifier", "table_name", "repository_name", "domain_name_prefix"}

// kmsAttributes are the arguments that choose a customer managed key.
var kmsAttributes = []string{"kms_key_id", "kms_master_key_id", "kms_key_arn", "kms_key", "encryption_key", "kms_key_name"}

type resourceFacts struct {
	module, typ, name string
	tagKeys           []string // nil: no tags argument
	tagSource         string   // the local or variable most of the tags come from
	nameText          string   // source text of the name argument
	hasKMS            bool
}

// LearnConventions reads the habits of the workspace's code: tags, names,
// layout, variables, version pins, state backends, reused modules,
// repetition and encryption. Conventions without enough evidence (three
// examples and a clear majority) are left out.
func LearnConventions(ws *Workspace) Conventions {
	var c Conventions
	var facts []resourceFacts
	defaultTags := map[string]bool{}
	type layout struct{ variables, outputs, versions, total int }
	var lay layout
	typed, described, vars := 0, 0, 0
	styles := map[string]int{}
	moduleStyles := map[string]int{}
	backends := map[string][]string{}
	locking := map[string]int{}
	callers := map[string]map[string]bool{} // local module dir -> calling modules
	registry := map[string]bool{}
	countN, forEachN := 0, 0
	thisLabels, childResources := 0, 0
	for _, m := range ws.Modules {
		if len(m.Files) == 0 {
			continue
		}
		lay.total++
		files := map[string]bool{}
		for _, f := range m.Files {
			files[f] = true
		}
		if files["variables.tf"] || len(m.Variables) == 0 {
			lay.variables++
		}
		if files["outputs.tf"] || len(m.Outputs) == 0 {
			lay.outputs++
		}
		if files["versions.tf"] || files["terraform.tf"] {
			lay.versions++
		}
		for _, v := range m.Variables {
			vars++
			if v.Type != "" {
				typed++
			}
			if strings.TrimSpace(v.Description) != "" {
				described++
			}
		}
		for _, req := range m.RequiredProviders {
			if s := constraintStyle(req.Version); s != "" {
				styles[s]++
			}
		}
		for _, call := range m.ModuleCalls {
			if isLocalSource(call.Source) {
				dir := filepath.Clean(filepath.Join(m.Dir, call.Source))
				if callers[dir] == nil {
					callers[dir] = map[string]bool{}
				}
				callers[dir][m.Dir] = true
				continue
			}
			registry[call.Source] = true
			if s := constraintStyle(call.Version); s != "" {
				moduleStyles[s]++
			}
		}
		for _, r := range m.Resources {
			if r.ForEach {
				forEachN++
			}
			if r.Count {
				countN++
			}
			if !m.Root {
				childResources++
				if r.Name == "this" || r.Name == "main" {
					thisLabels++
				}
			}
		}
		mf, backend := moduleFacts(m)
		facts = append(facts, mf.resources...)
		for k := range mf.defaultTags {
			defaultTags[k] = true
		}
		if m.Root && backend.kind != "" {
			backends[backend.kind] = append(backends[backend.kind], ws.relDir(m.Dir)+"|"+backend.key)
			if backend.lock != "" {
				locking[backend.lock]++
			}
		}
	}

	// Tags: the keys most tagged resources carry.
	keyCount := map[string]int{}
	sources := map[string]int{}
	for _, f := range facts {
		if !f.tagsKnown() {
			continue
		}
		c.Tagged++
		for _, k := range f.tagKeys {
			keyCount[k]++
		}
		if f.tagSource != "" {
			sources[f.tagSource]++
		}
	}
	if c.Tagged >= 3 {
		least := c.Tagged
		for k, n := range keyCount {
			if n*10 >= c.Tagged*7 {
				c.TagKeys = append(c.TagKeys, k)
				least = min(least, n)
			}
		}
		sort.Strings(c.TagKeys)
		if len(c.TagKeys) > 0 {
			c.TagCount = least
			line := fmt.Sprintf("Tags: %d of %d tagged resources carry %s", least, c.Tagged, strings.Join(c.TagKeys, ", "))
			if src, n := top(sources); n*10 >= c.Tagged*6 {
				line += fmt.Sprintf(" (from %s, merged with what is specific)", src)
			}
			c.Lines = append(c.Lines, line+".")
		}
	}
	for k := range defaultTags {
		c.DefaultTagKeys = append(c.DefaultTagKeys, k)
	}
	sort.Strings(c.DefaultTagKeys)
	if len(c.DefaultTagKeys) > 0 {
		c.Lines = append(c.Lines, "The AWS providers add the tags "+strings.Join(c.DefaultTagKeys, ", ")+" through default_tags: do not repeat them on resources.")
	}

	// Names: a shared start.
	prefixes := map[string]int{}
	for _, f := range facts {
		if f.nameText == "" {
			continue
		}
		c.Named++
		if p := namePrefix(f.nameText); p != "" {
			prefixes[p]++
		}
	}
	if p, n := top(prefixes); c.Named >= 3 && n >= 3 && n*10 >= c.Named*6 {
		c.NamePrefix, c.PrefixCount = p, n
		c.Lines = append(c.Lines, fmt.Sprintf("Names: %d of %d named resources start with \"%s\".", n, c.Named, p))
	}
	if childResources >= 3 && thisLabels*10 >= childResources*5 {
		c.Lines = append(c.Lines, "Child modules call their main resource of a type \"this\" (or \"main\").")
	}

	// Layout and variables.
	if lay.total >= 2 {
		var keep []string
		if lay.variables*10 >= lay.total*8 {
			keep = append(keep, "variables.tf")
		}
		if lay.outputs*10 >= lay.total*8 {
			keep = append(keep, "outputs.tf")
		}
		if lay.versions*10 >= lay.total*8 {
			keep = append(keep, "versions.tf")
		}
		if len(keep) > 0 {
			c.Lines = append(c.Lines, fmt.Sprintf("Layout: modules keep %s (%d modules).", joinAnd(keep), lay.total))
		}
	}
	if vars >= 5 {
		var parts []string
		if typed*10 >= vars*9 {
			parts = append(parts, "a type")
		}
		if described*10 >= vars*9 {
			parts = append(parts, "a description")
		}
		if len(parts) > 0 {
			c.Lines = append(c.Lines, fmt.Sprintf("Variables have %s (%d variables).", joinAnd(parts), vars))
		}
	}

	// Version pins.
	if s, n := top(styles); n >= 2 && n*10 >= sum(styles)*7 {
		c.Lines = append(c.Lines, fmt.Sprintf("Provider versions are pinned with %s (%d of %d constraints).", s, n, sum(styles)))
	}
	if s, n := top(moduleStyles); n >= 2 && n*10 >= sum(moduleStyles)*7 {
		c.Lines = append(c.Lines, fmt.Sprintf("Registry modules are pinned %s (%d of %d calls).", s, n, sum(moduleStyles)))
	}

	// State.
	for kind, roots := range backends {
		if len(roots) < 1 {
			continue
		}
		var keys []string
		for _, r := range roots {
			_, key, _ := strings.Cut(r, "|")
			if key != "" {
				keys = append(keys, key)
			}
		}
		line := fmt.Sprintf("State: the %s backend in %d root module(s)", kind, len(roots))
		if len(keys) > 0 {
			sort.Strings(keys)
			if len(keys) > 3 {
				keys = append(keys[:3], "...")
			}
			line += ", keys such as " + strings.Join(keys, ", ")
		}
		if l, n := top(locking); n > 0 {
			line += ", locking with " + l
		}
		c.Lines = append(c.Lines, line+".")
	}

	// Reuse.
	var shared []string
	for dir, cs := range callers {
		if len(cs) >= 2 {
			shared = append(shared, fmt.Sprintf("%s (%d callers)", ws.relDir(dir), len(cs)))
		}
	}
	sort.Strings(shared)
	if len(shared) > 0 {
		c.Lines = append(c.Lines, "Shared local modules: "+strings.Join(shared, ", ")+"; reuse them before writing new resources of their kind.")
	}
	if len(registry) > 0 {
		var srcs []string
		for s := range registry {
			srcs = append(srcs, s)
		}
		sort.Strings(srcs)
		if len(srcs) > 5 {
			srcs = append(srcs[:5], "...")
		}
		c.Lines = append(c.Lines, "Registry modules in use: "+strings.Join(srcs, ", ")+".")
	}
	if forEachN+countN >= 3 {
		switch {
		case forEachN*10 >= (forEachN+countN)*7:
			c.Lines = append(c.Lines, fmt.Sprintf("Repetition uses for_each (%d) rather than count (%d).", forEachN, countN))
		case countN*10 >= (forEachN+countN)*7:
			c.Lines = append(c.Lines, fmt.Sprintf("Repetition uses count (%d) rather than for_each (%d).", countN, forEachN))
		}
	}

	// Encryption.
	kms := 0
	for _, f := range facts {
		if f.hasKMS {
			kms++
		}
	}
	if kms >= 3 {
		c.Lines = append(c.Lines, fmt.Sprintf("Encryption uses customer managed KMS keys (%d resources set one): give new data stores a key too.", kms))
	}
	return c
}

type moduleFactsResult struct {
	resources   []resourceFacts
	defaultTags map[string]bool
}

type backendFacts struct{ kind, key, lock string }

// moduleFacts parses a module's files for the facts LearnConventions needs.
func moduleFacts(m *Module) (moduleFactsResult, backendFacts) {
	out := moduleFactsResult{defaultTags: map[string]bool{}}
	var backend backendFacts
	type parsed struct {
		body *hclsyntax.Body
		src  []byte
	}
	var files []parsed
	localKeys := map[string][]string{}
	for _, name := range m.Files {
		if !strings.HasSuffix(name, ".tf") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(m.Dir, name))
		if err != nil {
			continue
		}
		f, diags := hclsyntax.ParseConfig(src, name, hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		body := f.Body.(*hclsyntax.Body)
		files = append(files, parsed{body, src})
		for _, b := range body.Blocks {
			if b.Type != "locals" {
				continue
			}
			for lname, a := range b.Body.Attributes {
				if keys, ok := objectKeys(a.Expr); ok {
					localKeys["local."+lname] = keys
				}
			}
		}
	}
	for _, f := range files {
		for _, b := range f.body.Blocks {
			switch {
			case b.Type == "resource" && len(b.Labels) == 2:
				rf := resourceFacts{module: m.Dir, typ: b.Labels[0], name: b.Labels[1]}
				tagsAttr := b.Body.Attributes["tags"]
				if tagsAttr == nil {
					tagsAttr = b.Body.Attributes["labels"]
				}
				if tagsAttr != nil {
					rf.tagKeys, rf.tagSource = tagKeysOf(tagsAttr.Expr, localKeys)
					if rf.tagKeys == nil {
						rf.tagKeys = []string{}
					}
				}
				for _, n := range nameAttributes {
					if a := b.Body.Attributes[n]; a != nil {
						r := a.Expr.Range()
						rf.nameText = string(f.src[r.Start.Byte:r.End.Byte])
						break
					}
				}
				for _, k := range kmsAttributes {
					if b.Body.Attributes[k] != nil {
						rf.hasKMS = true
					}
				}
				out.resources = append(out.resources, rf)
			case b.Type == "provider" && len(b.Labels) == 1 && b.Labels[0] == "aws":
				for _, dt := range b.Body.Blocks {
					if dt.Type != "default_tags" {
						continue
					}
					if a := dt.Body.Attributes["tags"]; a != nil {
						keys, _ := tagKeysOf(a.Expr, localKeys)
						for _, k := range keys {
							out.defaultTags[k] = true
						}
					}
				}
			case b.Type == "terraform":
				for _, bb := range b.Body.Blocks {
					if bb.Type != "backend" || len(bb.Labels) != 1 {
						continue
					}
					backend.kind = bb.Labels[0]
					for _, k := range []string{"key", "prefix"} {
						if a := bb.Body.Attributes[k]; a != nil {
							if v, diags := a.Expr.Value(nil); !diags.HasErrors() && v.Type().FriendlyName() == "string" {
								backend.key = v.AsString()
							}
						}
					}
					switch {
					case bb.Body.Attributes["use_lockfile"] != nil:
						backend.lock = "use_lockfile"
					case bb.Body.Attributes["dynamodb_table"] != nil:
						backend.lock = "a DynamoDB table"
					}
				}
			}
		}
	}
	return out, backend
}

// tagKeysOf reads the keys a tags expression sets: an object, a local that
// holds one, or merge() of those; source names the local or variable the
// tags come from.
func tagKeysOf(expr hclsyntax.Expression, localKeys map[string][]string) ([]string, string) {
	seen := map[string]bool{}
	source := ""
	var walk func(e hclsyntax.Expression)
	walk = func(e hclsyntax.Expression) {
		switch t := e.(type) {
		case *hclsyntax.ObjectConsExpr:
			if keys, ok := objectKeys(t); ok {
				for _, k := range keys {
					seen[k] = true
				}
			}
		case *hclsyntax.ScopeTraversalExpr:
			name := traversalName(t.Traversal)
			if keys, ok := localKeys[name]; ok {
				for _, k := range keys {
					seen[k] = true
				}
			}
			if source == "" && (strings.HasPrefix(name, "local.") || strings.HasPrefix(name, "var.")) {
				source = name
			}
		case *hclsyntax.FunctionCallExpr:
			if t.Name == "merge" {
				for _, a := range t.Args {
					walk(a)
				}
			}
		}
	}
	walk(expr)
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys, source
}

// objectKeys reads the literal keys of an object expression.
func objectKeys(expr hclsyntax.Expression) ([]string, bool) {
	obj, ok := expr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return nil, false
	}
	var keys []string
	for _, item := range obj.Items {
		k, ok := item.KeyExpr.(*hclsyntax.ObjectConsKeyExpr)
		if !ok {
			continue
		}
		if name := hcl.ExprAsKeyword(k.Wrapped); name != "" {
			keys = append(keys, name)
			continue
		}
		if v, diags := k.Wrapped.Value(nil); !diags.HasErrors() && v.Type().FriendlyName() == "string" {
			keys = append(keys, v.AsString())
		}
	}
	return keys, true
}

func traversalName(t hcl.Traversal) string {
	var parts []string
	for _, s := range t {
		switch x := s.(type) {
		case hcl.TraverseRoot:
			parts = append(parts, x.Name)
		case hcl.TraverseAttr:
			parts = append(parts, x.Name)
		default:
			return strings.Join(parts, ".")
		}
		if len(parts) == 2 {
			break
		}
	}
	return strings.Join(parts, ".")
}

// namePrefix is the shared start of a templated name: everything before
// its last literal part when that starts with - or _ ("${var.env}-web"
// gives "${var.env}-"); empty for literal names.
func namePrefix(text string) string {
	if !strings.HasPrefix(text, "\"") || !strings.Contains(text, "${") {
		return ""
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(text, "\""), "\"")
	end := strings.LastIndex(inner, "}")
	if end < 0 || end+1 >= len(inner) {
		return ""
	}
	tail := inner[end+1:]
	if tail[0] != '-' && tail[0] != '_' && tail[0] != '/' {
		return ""
	}
	return inner[:end+2]
}

// constraintStyle classifies a version constraint: ~> (pessimistic), >=
// (lower bound only), exact, or a range.
func constraintStyle(c string) string {
	c = strings.TrimSpace(c)
	switch {
	case c == "":
		return ""
	case strings.HasPrefix(c, "~>"):
		return "~>"
	case strings.Contains(c, ","):
		return "a range"
	case strings.HasPrefix(c, ">="):
		return ">= only"
	case strings.HasPrefix(c, "="), c[0] >= '0' && c[0] <= '9':
		return "to exact versions"
	}
	return ""
}

func isLocalSource(src string) bool {
	return strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../")
}

func (ws *Workspace) relDir(dir string) string {
	if r, err := filepath.Rel(ws.Root, dir); err == nil {
		if r == "." {
			return "the root module"
		}
		return filepath.ToSlash(r)
	}
	return dir
}

func top(m map[string]int) (string, int) {
	best, n := "", 0
	for k, v := range m {
		if v > n || v == n && k < best {
			best, n = k, v
		}
	}
	return best, n
}

func sum(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

func joinAnd(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// tagsKnown says whether the tag keys a resource sets are known: tags that
// come whole from a variable, or from a local that is not an object, are
// decided elsewhere.
func (f resourceFacts) tagsKnown() bool {
	return f.tagKeys != nil && (len(f.tagKeys) > 0 || f.tagSource == "")
}

// notesFor compares a resource against the conventions: tag keys most
// resources carry that it lacks, and a name that does not start the way
// most do.
func (c Conventions) notesFor(f resourceFacts) []string {
	var out []string
	if len(c.TagKeys) > 0 && (f.tagsKnown() || f.tagKeys == nil && taggable(f.typ)) {
		have := map[string]bool{}
		for _, k := range f.tagKeys {
			have[k] = true
		}
		for _, k := range c.DefaultTagKeys {
			have[k] = true
		}
		var missing []string
		for _, k := range c.TagKeys {
			if !have[k] {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			out = append(out, fmt.Sprintf("%s.%s has no tag %s, which %d of %d tagged resources here carry", f.typ, f.name, strings.Join(missing, ", "), c.TagCount, c.Tagged))
		}
	}
	if c.NamePrefix != "" && f.nameText != "" && !strings.Contains(f.nameText, c.NamePrefix) {
		out = append(out, fmt.Sprintf("%s.%s is named %s; %d of %d names here start with \"%s\"", f.typ, f.name, f.nameText, c.PrefixCount, c.Named, c.NamePrefix))
	}
	return out
}

// taggable is a cheap guess at whether a resource type takes tags: most
// AWS resources do, settings and attachments do not.
func taggable(typ string) bool {
	if !strings.HasPrefix(typ, "aws_") {
		return false
	}
	for _, s := range []string{"_attachment", "_association", "_policy", "_configuration", "_rule", "_permission", "_version", "_block", "_membership", "_route", "_record"} {
		if strings.HasSuffix(typ, s) || strings.Contains(typ, s+"_") {
			return false
		}
	}
	return true
}

// NewResourceNotes checks the resources of a module that are not in old
// (addresses type.name the module had when the turn began) against the
// conventions.
func (c Conventions) NewResourceNotes(m *Module, old map[string]bool) []string {
	if len(c.Lines) == 0 {
		return nil
	}
	mf, _ := moduleFacts(m)
	var out []string
	for _, f := range mf.resources {
		if old[f.typ+"."+f.name] {
			continue
		}
		out = append(out, c.notesFor(f)...)
	}
	return out
}
