package terraform

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

// Names of what a virtual plan adds to its scratch copy.
const (
	vplanTestFile   = "zz_terrafy_virtual_plan.tftest.hcl"
	vplanBaseDir    = ".terrafy-base"
	vplanStateKey   = "terrafy_virtual_plan"
	vplanOffline    = "terrafy_offline"
	vplanDataOutput = "terrafy_data_"
	vplanEmptyState = "terrafy-empty.tfstate"
	vplanRealAlias  = "terrafy_real"
	vplanRealRun    = "head_real"
)

// sanitized is what sanitizeTree took out, by module directory.
type sanitized struct {
	// imports are the targets of import blocks.
	imports map[string][]string
	// protected are the resources that had prevent_destroy = true.
	protected map[string][]string
}

// sanitizeTree rewrites every .tf file below dir so that a virtual plan can
// apply the base version with mocked providers and nothing runs or leaves
// the machine: provisioners and connections go (the base version is
// applied, and a local-exec provisioner would run its command), import
// blocks go (a mocked provider cannot import), backend and cloud blocks go,
// prevent_destroy goes (the test destroys its own state at the end), and
// terraform_remote_state reads an empty local state with defaults for the
// outputs the module uses instead of the real state. Directories named
// .terraform are skipped unless dir is one. A JSON configuration with a
// provisioner is refused, since it is not rewritten.
func sanitizeTree(dir, emptyState string, out *sanitized) error {
	if out.imports == nil {
		out.imports, out.protected = map[string][]string{}, map[string][]string{}
	}
	keys := map[string]map[string]map[string]*keyUse{}
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".terraform" && path != dir {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		switch {
		case strings.HasSuffix(name, ".tf.json"):
			data, err := os.ReadFile(path)
			if err == nil && (strings.Contains(string(data), `"provisioner"`) || strings.Contains(string(data), `"terraform_remote_state"`)) {
				return fmt.Errorf("%s: provisioners and remote state in JSON configuration are not rewritten for a virtual plan", relOrBase(dir, path))
			}
			return nil
		case !strings.HasSuffix(name, ".tf"):
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		moduleDir := filepath.Dir(path)
		if keys[moduleDir] == nil {
			keys[moduleDir] = remoteStateKeys(moduleDir)
		}
		res, imp, protected, err := sanitizeFile(path, src, keys[moduleDir], emptyState)
		if err != nil {
			// A file that does not parse is no configuration Terraform
			// loads (a template, say), and if it were, Terraform would stop.
			return nil
		}
		out.imports[moduleDir] = append(out.imports[moduleDir], imp...)
		out.protected[moduleDir] = append(out.protected[moduleDir], protected...)
		if string(res) == string(src) {
			return nil
		}
		// A copy may link to the original; never write through the link.
		_ = os.Remove(path)
		return os.WriteFile(path, res, 0o644)
	})
}

func relOrBase(dir, path string) string {
	if rel, err := filepath.Rel(dir, path); err == nil {
		return filepath.ToSlash(rel)
	}
	return filepath.Base(path)
}

// sanitizeFile rewrites one file; see sanitizeTree. keys lists, per
// terraform_remote_state data source of the module, the outputs the module
// reads and whether it indexes them like a list. It returns the import
// targets it took out and the resources that had prevent_destroy = true.
func sanitizeFile(name string, src []byte, keys map[string]map[string]*keyUse, emptyState string) ([]byte, []string, []string, error) {
	f, diags := hclwrite.ParseConfig(src, name, hcl.InitialPos)
	if diags.HasErrors() {
		return nil, nil, nil, fmt.Errorf("%s", diags.Error())
	}
	body := f.Body()
	var imports, protected []string
	for _, b := range body.Blocks() {
		labels := b.Labels()
		switch b.Type() {
		case "resource":
			for _, inner := range b.Body().Blocks() {
				switch inner.Type() {
				case "provisioner", "connection":
					b.Body().RemoveBlock(inner)
				case "lifecycle":
					if a := inner.Body().GetAttribute("prevent_destroy"); a != nil {
						if strings.TrimSpace(string(a.Expr().BuildTokens(nil).Bytes())) == "true" && len(labels) == 2 {
							protected = append(protected, labels[0]+"."+labels[1])
						}
						inner.Body().RemoveAttribute("prevent_destroy")
					}
				}
			}
		case "import":
			if a := b.Body().GetAttribute("to"); a != nil {
				imports = append(imports, strings.TrimSpace(string(a.Expr().BuildTokens(nil).Bytes())))
			}
			body.RemoveBlock(b)
		case "terraform":
			for _, inner := range b.Body().Blocks() {
				if inner.Type() == "backend" || inner.Type() == "cloud" {
					b.Body().RemoveBlock(inner)
				}
			}
		case "data":
			if len(labels) == 2 && labels[0] == "terraform_remote_state" {
				rewriteRemoteState(b.Body(), keys[labels[1]], emptyState, labels[1])
			}
		}
	}
	return f.Bytes(), imports, protected, nil
}

// rewriteRemoteState points a terraform_remote_state data source at an
// empty local state and gives every output the module reads a default
// that names it: data.terraform_remote_state.network.outputs.vpc_id reads
// "terraform_remote_state.network.vpc_id". An output read like a list
// gets a list, one read by key a map, one read by attribute an object.
// Defaults the block sets itself win.
func rewriteRemoteState(body *hclwrite.Body, keys map[string]*keyUse, emptyState, name string) {
	var orig string
	if a := body.GetAttribute("defaults"); a != nil {
		orig = strings.TrimSpace(string(a.Expr().BuildTokens(nil).Bytes()))
	}
	for _, attr := range []string{"backend", "config", "workspace", "defaults"} {
		body.RemoveAttribute(attr)
	}
	body.SetAttributeValue("backend", cty.StringVal("local"))
	body.SetAttributeValue("config", cty.ObjectVal(map[string]cty.Value{"path": cty.StringVal(filepath.ToSlash(emptyState))}))
	var names []string
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("{")
	for i, k := range names {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s = %s", hclString(k), keys[k].literal("terraform_remote_state."+name+"."+k, k))
	}
	b.WriteString("}")
	defaults := b.String()
	if orig != "" {
		defaults = "merge(" + defaults + ", " + orig + ")"
	}
	body.SetAttributeRaw("defaults", exprTokens(defaults))
}

// keyUse is how a module reads one output of a remote state.
type keyUse struct {
	list  bool     // by a number, with a splat, or named like a list
	keys  []string // by these string keys: a map
	attrs []string // by these attributes: an object
}

// literal is a default of the shape the module reads, values naming the
// output.
func (u *keyUse) literal(token, key string) string {
	switch {
	case u == nil:
		return hclString(token)
	case len(u.attrs) > 0:
		parts := make([]string, 0, len(u.attrs))
		for _, a := range u.attrs {
			parts = append(parts, hclString(a)+" = "+hclString(token+"."+a))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case len(u.keys) > 0:
		parts := make([]string, 0, len(u.keys))
		for _, k := range u.keys {
			parts = append(parts, hclString(k)+" = "+hclString(token+"."+k))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case u.list || listName(key):
		return "[" + hclString(token) + "]"
	}
	return hclString(token)
}

// exprTokens returns the tokens of an HCL expression.
func exprTokens(expr string) hclwrite.Tokens {
	f, diags := hclwrite.ParseConfig([]byte("x = "+expr+"\n"), "expr.hcl", hcl.InitialPos)
	if diags.HasErrors() {
		return hclwrite.TokensForValue(cty.NullVal(cty.DynamicPseudoType))
	}
	return f.Body().GetAttribute("x").Expr().BuildTokens(nil)
}

// remoteStateKeys reads which outputs of each terraform_remote_state data
// source the module in dir uses, and how: indexed like a list, by key like
// a map, or by attribute like an object.
func remoteStateKeys(dir string) map[string]map[string]*keyUse {
	out := map[string]map[string]*keyUse{}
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
			if !ok {
				return nil
			}
			name, key, next := remoteStateUse(ste.Traversal)
			if name == "" {
				return nil
			}
			if out[name] == nil {
				out[name] = map[string]*keyUse{}
			}
			u := out[name][key]
			if u == nil {
				u = &keyUse{}
				out[name][key] = u
			}
			switch st := next.(type) {
			case hcl.TraverseSplat:
				u.list = true
			case hcl.TraverseIndex:
				if st.Key.Type() == cty.String && st.Key.IsKnown() {
					if k := st.Key.AsString(); !slices.Contains(u.keys, k) {
						u.keys = append(u.keys, k)
					}
				} else {
					u.list = true
				}
			case hcl.TraverseAttr:
				if !slices.Contains(u.attrs, st.Name) {
					u.attrs = append(u.attrs, st.Name)
				}
			}
			return nil
		})
	}
	return out
}

// remoteStateUse reads data.terraform_remote_state.<name>[i].outputs.<key>
// and the step that follows it.
func remoteStateUse(t hcl.Traversal) (name, key string, next hcl.Traverser) {
	steps := append([]hcl.Traverser{}, t...)
	if len(steps) < 4 {
		return "", "", nil
	}
	root, ok := steps[0].(hcl.TraverseRoot)
	if !ok || root.Name != "data" {
		return "", "", nil
	}
	if a, ok := steps[1].(hcl.TraverseAttr); !ok || a.Name != "terraform_remote_state" {
		return "", "", nil
	}
	a, ok := steps[2].(hcl.TraverseAttr)
	if !ok {
		return "", "", nil
	}
	name = a.Name
	i := 3
	if _, ok := steps[i].(hcl.TraverseIndex); ok {
		i++
	}
	if i >= len(steps) {
		return "", "", nil
	}
	if o, ok := steps[i].(hcl.TraverseAttr); !ok || o.Name != "outputs" {
		return "", "", nil
	}
	i++
	if i >= len(steps) {
		return "", "", nil
	}
	switch s := steps[i].(type) {
	case hcl.TraverseAttr:
		key = s.Name
	case hcl.TraverseIndex:
		if s.Key.Type() == cty.String && s.Key.IsKnown() {
			key = s.Key.AsString()
		}
	}
	if key == "" {
		return "", "", nil
	}
	if i+1 < len(steps) {
		next = steps[i+1]
	}
	return name, key, next
}

// listName says whether an output's name reads like a list: subnet_ids,
// private_subnets, availability_zones.
func listName(key string) bool {
	k := strings.ToLower(key)
	return strings.HasSuffix(k, "_ids") || strings.HasSuffix(k, "_arns") || strings.HasSuffix(k, "_names") ||
		strings.HasSuffix(k, "_list") || strings.HasSuffix(k, "subnets") || strings.HasSuffix(k, "zones")
}

// redirectPolicyDocs makes the root module's aws_iam_policy_document data
// sources use an offline configuration of the real AWS provider: they
// compute their JSON locally, without API calls, so a changed statement
// shows in the policies that use it. Everything else stays mocked. It
// returns how many it redirected and the provider's local name.
func redirectPolicyDocs(dir string, m *Module) (int, string, error) {
	local := ""
	for _, b := range m.DataSources {
		if b.Type != "aws_iam_policy_document" {
			continue
		}
		l, src := m.ProviderFor(b.Type, "")
		if FullAddress(src) != FullAddress("hashicorp/aws") {
			return 0, "", nil
		}
		local = l
	}
	if local == "" {
		return 0, "", nil
	}
	n := 0
	for _, name := range m.Files {
		if !strings.HasSuffix(name, ".tf") {
			continue
		}
		path := filepath.Join(dir, name)
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		f, diags := hclwrite.ParseConfig(src, name, hcl.InitialPos)
		if diags.HasErrors() {
			return 0, "", fmt.Errorf("%s: %s", name, diags.Error())
		}
		changed := false
		for _, b := range f.Body().Blocks() {
			if b.Type() == "data" && len(b.Labels()) == 2 && b.Labels()[0] == "aws_iam_policy_document" {
				b.Body().SetAttributeTraversal("provider", hcl.Traversal{hcl.TraverseRoot{Name: local}, hcl.TraverseAttr{Name: vplanOffline}})
				changed = true
				n++
			}
		}
		if changed {
			if err := os.WriteFile(path, f.Bytes(), 0o644); err != nil {
				return 0, "", err
			}
		}
	}
	text := "# Written by Terrafy for a virtual plan: policy documents are computed by the real\n" +
		"# provider with fake credentials, which needs no API call. Everything else is mocked.\n" +
		fmt.Sprintf("provider %q {\n  alias                       = %q\n  region                      = \"us-east-1\"\n", local, vplanOffline) +
		"  access_key                  = \"terrafy-offline\"\n  secret_key                  = \"terrafy-offline\"\n" + offlineProvider + "}\n"
	return n, local, os.WriteFile(filepath.Join(dir, "zz_terrafy_offline_provider.tf"), []byte(text), 0o644)
}

// writeDataOutputs adds an output for every top-level data source of a
// root module, so the virtual plan shows when a data source is read with
// other arguments: its mocked result does not change, but the real one
// would (another image filter, another account's state). Outputs are
// sensitive, since a data source may return secrets.
func writeDataOutputs(dir string, m *Module) error {
	if len(m.DataSources) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("# Written by Terrafy for a virtual plan: the arguments of each data source.\n")
	seen := map[string]bool{}
	for _, d := range m.DataSources {
		name := dataOutputName(d.Type, d.Name)
		if seen[name] {
			continue
		}
		seen[name] = true
		fmt.Fprintf(&b, "output %q {\n  value     = data.%s.%s\n  sensitive = true\n}\n", name, d.Type, d.Name)
	}
	return os.WriteFile(filepath.Join(dir, "zz_terrafy_data_outputs.tf"), []byte(b.String()), 0o644)
}

func dataOutputName(typ, name string) string { return vplanDataOutput + typ + "__" + name }

// dataAddressOfOutput reverses dataOutputName.
func dataAddressOfOutput(output string) (string, bool) {
	rest, ok := strings.CutPrefix(output, vplanDataOutput)
	if !ok {
		return "", false
	}
	typ, name, ok := strings.Cut(rest, "__")
	if !ok {
		return "", false
	}
	return "data." + typ + "." + name, true
}

// varValues returns the HCL source of the values a module's variables get
// from terraform.tfvars, *.auto.tfvars (and their JSON forms) in its
// directory, then from the extra files, later files winning. Terraform
// would load the first two itself; the virtual plan sets them per run, so
// each side gets its own.
func varValues(dir string, extra []string) (map[string]string, error) {
	var files []string
	for _, n := range []string{"terraform.tfvars", "terraform.tfvars.json"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			files = append(files, filepath.Join(dir, n))
		}
	}
	entries, _ := os.ReadDir(dir)
	var auto []string
	for _, e := range entries {
		if !e.IsDir() && (strings.HasSuffix(e.Name(), ".auto.tfvars") || strings.HasSuffix(e.Name(), ".auto.tfvars.json")) {
			auto = append(auto, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(auto)
	files = append(files, auto...)
	for _, f := range extra {
		if !filepath.IsAbs(f) {
			f = filepath.Join(dir, f)
		}
		files = append(files, f)
	}
	out := map[string]string{}
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(path, ".json") {
			var vals map[string]any
			if err := json.Unmarshal(src, &vals); err != nil {
				return nil, fmt.Errorf("%s: %v", filepath.Base(path), err)
			}
			for k, v := range vals {
				out[k] = hclLiteral(v)
			}
			continue
		}
		file, diags := hclsyntax.ParseConfig(src, filepath.Base(path), hcl.InitialPos)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s", diags.Error())
		}
		for name, attr := range file.Body.(*hclsyntax.Body).Attributes {
			rng := attr.Expr.Range()
			out[name] = string(src[rng.Start.Byte:rng.End.Byte])
		}
	}
	return out, nil
}

// removeVarFiles deletes the variable files Terraform loads by itself.
func removeVarFiles(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() {
			continue
		}
		if n == "terraform.tfvars" || n == "terraform.tfvars.json" || strings.HasSuffix(n, ".auto.tfvars") || strings.HasSuffix(n, ".auto.tfvars.json") {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
}

// hclLiteral renders a JSON value as an HCL literal.
func hclLiteral(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case string:
		return hclString(t)
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			parts[i] = hclLiteral(e)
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
			parts[i] = hclString(k) + " = " + hclLiteral(t[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "null"
}

// hclString quotes a string for HCL: template sequences are escaped, so
// "${x}" stays text.
func hclString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '$', '%':
			b.WriteRune(r)
			if i+1 < len(s) && s[i+1] == '{' {
				b.WriteRune(r)
			}
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// mockAttrLiteral returns an HCL literal for a computed attribute of the
// object at addr: a value of the attribute's type that names the object
// (data.aws_ami.ubuntu.id), so a reference that switches objects changes
// the value, in the format providers check where they check one.
func mockAttrLiteral(addr, typ, attr string, a *tfjson.SchemaAttribute) string {
	if a.AttributeNestedType != nil {
		obj := nestedObjectLiteral(addr, typ, attr, a.AttributeNestedType.Attributes)
		switch a.AttributeNestedType.NestingMode {
		case tfjson.SchemaNestingModeList, tfjson.SchemaNestingModeSet:
			return "[" + obj + "]"
		case tfjson.SchemaNestingModeMap:
			return "{}"
		}
		return obj
	}
	return literalForType(addr, typ, attr, a.AttributeType)
}

func nestedObjectLiteral(addr, typ, attr string, attrs map[string]*tfjson.SchemaAttribute) string {
	names := make([]string, 0, len(attrs))
	for n := range attrs {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, n := range names {
		parts = append(parts, hclString(n)+" = "+mockAttrLiteral(addr, typ, attr+"."+n, attrs[n]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func literalForType(addr, typ, attr string, t cty.Type) string {
	if v := uniqueFormatValue(addr, typ, lastSegment(attr)); v != "" && literalFits(v, t) {
		return v
	}
	switch {
	case t == cty.String:
		return hclString(computedToken + addr + "." + attr)
	case t == cty.Number:
		return "1"
	case t == cty.Bool:
		return "false"
	case t.IsListType() || t.IsSetType():
		return "[" + literalForType(addr, typ, attr, t.ElementType()) + "]"
	case t.IsMapType():
		return "{}"
	case t.IsObjectType():
		types := t.AttributeTypes()
		names := make([]string, 0, len(types))
		for n := range types {
			names = append(names, n)
		}
		sort.Strings(names)
		parts := make([]string, 0, len(names))
		for _, n := range names {
			parts = append(parts, hclString(n)+" = "+literalForType(addr, typ, attr+"."+n, types[n]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case t.IsTupleType():
		var parts []string
		for i, et := range t.TupleElementTypes() {
			parts = append(parts, literalForType(addr, typ, fmt.Sprintf("%s.%d", attr, i), et))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return "null"
}

func lastSegment(attr string) string {
	if i := strings.LastIndexByte(attr, '.'); i >= 0 {
		return attr[i+1:]
	}
	return attr
}

// literalFits says whether a format value has the attribute's type.
func literalFits(v string, t cty.Type) bool {
	switch {
	case strings.HasPrefix(v, `"`):
		return t == cty.String
	case strings.HasPrefix(v, "["):
		return (t.IsListType() || t.IsSetType()) && t.ElementType() == cty.String
	}
	return false
}

// computedToken starts the mock value of a computed string: the rest names
// the object and attribute it belongs to.
const computedToken = "computed:"

var nonNameChars = regexp.MustCompile(`[^A-Za-z0-9+=,.@_-]+`)

// uniqueFormatValue is mockFormatValue with values that differ per object
// where the format leaves room: each role gets its own ARN, each network
// its own CIDR block, so references stay apart.
func uniqueFormatValue(addr, typ, attr string) string {
	v := mockFormatValue(typ, attr)
	if v == "" {
		return ""
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(addr + "." + attr))
	n := h.Sum32()
	a := strings.ToLower(attr)
	switch {
	case strings.Contains(a, "ipv6") && strings.Contains(a, "cidr"):
		return fmt.Sprintf(`"2001:db8:%x::/56"`, n%0xffff)
	case strings.Contains(a, "cidr"):
		return fmt.Sprintf(`"10.%d.0.0/16"`, 1+n%250)
	case strings.HasPrefix(v, `"arn:`) && strings.Contains(v, "mock"):
		// Each object its own ARN: its address where the name goes.
		name := nonNameChars.ReplaceAllString(addr, "-")
		if len(name) > 56 {
			name = fmt.Sprintf("%s-%08x", name[:47], n)
		}
		i := strings.LastIndex(v, "mock")
		return v[:i] + name + v[i+len("mock"):]
	case regexp.MustCompile(`^"[a-z]+-0123456789abcdef0"$`).MatchString(v):
		// EC2 ids: vpc-, subnet-, sg- with a hex part per object.
		prefix := v[1 : strings.IndexByte(v, '-')+1]
		return fmt.Sprintf(`"%s%017x"`, prefix, uint64(n)*2654435761%(1<<60))
	case v == `"10.0.0.10"`:
		return fmt.Sprintf(`"10.%d.%d.%d"`, 1+n%250, 1+(n>>8)%250, 1+(n>>16)%250)
	case v == `"00000000-0000-0000-0000-000000000000"`:
		return fmt.Sprintf(`"00000000-0000-0000-0000-%012x"`, uint64(n)*2654435761%(1<<48))
	}
	return v
}

// renderOverride writes an override_data or override_resource block.
func renderOverride(b *strings.Builder, kind, target string, values map[string]string, indent string) {
	names := make([]string, 0, len(values))
	for n := range values {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Fprintf(b, "%soverride_%s {\n%s  target = %s\n%s  values = {\n", indent, kind, indent, target, indent)
	for _, n := range names {
		fmt.Fprintf(b, "%s    %s = %s\n", indent, n, values[n])
	}
	fmt.Fprintf(b, "%s  }\n%s}\n", indent, indent)
}
