package iamsim

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/gocty"

	"github.com/SomnaiseResearch/terrafy/internal/policy"
)

// Model is what a module's configuration says about IAM.
type Model struct {
	Dir     string
	Region  string
	Account string
	// Principals are the roles and users, by address.
	Principals map[string]*Principal
	// Objects are the resources the configuration creates, by address.
	Objects map[string]*Object
	// Notes say what the simulation could not read.
	Notes []string

	l *loader
}

// Object is a resource the configuration creates.
type Object struct {
	Address string
	Type    string
	ARN     string
	File    string
	Line    int
	// Values are its arguments as far as they are known statically.
	Values map[string]cty.Value
	// Policies are the statements of the resource policies on it.
	Policies []Statement
	// KeyPolicy is set for a KMS key whose configuration writes the key
	// policy.
	KeyPolicy bool
	// PolicyUnknown is set when a resource policy on it is not known.
	PolicyUnknown bool
}

// Target returns the object as the target of an action.
func (o *Object) Target() Target {
	return Target{Address: o.Address, ARN: o.ARN, Policies: o.Policies, KMS: o.Type == "aws_kms_key", KeyPolicy: o.KeyPolicy || o.PolicyUnknown, PolicyUnknown: o.PolicyUnknown}
}

// arnFormats build ARNs from names: {region}, {account}, {path} and
// {name} are filled in.
var arnFormats = map[string]string{
	"aws_s3_bucket":             "arn:aws:s3:::{name}",
	"aws_sqs_queue":             "arn:aws:sqs:{region}:{account}:{name}",
	"aws_sns_topic":             "arn:aws:sns:{region}:{account}:{name}",
	"aws_dynamodb_table":        "arn:aws:dynamodb:{region}:{account}:table/{name}",
	"aws_lambda_function":       "arn:aws:lambda:{region}:{account}:function:{name}",
	"aws_cloudwatch_log_group":  "arn:aws:logs:{region}:{account}:log-group:{name}",
	"aws_kinesis_stream":        "arn:aws:kinesis:{region}:{account}:stream/{name}",
	"aws_ecr_repository":        "arn:aws:ecr:{region}:{account}:repository/{name}",
	"aws_sfn_state_machine":     "arn:aws:states:{region}:{account}:stateMachine:{name}",
	"aws_cloudwatch_event_bus":  "arn:aws:events:{region}:{account}:event-bus/{name}",
	"aws_cloudwatch_event_rule": "arn:aws:events:{region}:{account}:rule/{name}",
	"aws_secretsmanager_secret": "arn:aws:secretsmanager:{region}:{account}:secret:{name}-{suffix}",
	"aws_ssm_parameter":         "arn:aws:ssm:{region}:{account}:parameter{slashname}",
	"aws_kms_key":               "arn:aws:kms:{region}:{account}:key/{key_id}",
	"aws_iam_role":              "arn:aws:iam::{account}:role{path}{name}",
	"aws_iam_user":              "arn:aws:iam::{account}:user{path}{name}",
	"aws_iam_group":             "arn:aws:iam::{account}:group{path}{name}",
	"aws_iam_policy":            "arn:aws:iam::{account}:policy{path}{name}",
}

// nameAttrs are the arguments that name an object, where not "name".
var nameAttrs = map[string]string{
	"aws_s3_bucket":       "bucket",
	"aws_lambda_function": "function_name",
}

// idIs says what the id of an object is.
var idIs = map[string]string{
	"aws_s3_bucket": "name", "aws_iam_role": "name", "aws_iam_user": "name", "aws_iam_group": "name",
	"aws_dynamodb_table": "name", "aws_lambda_function": "name", "aws_cloudwatch_log_group": "name",
	"aws_ssm_parameter": "name", "aws_ecr_repository": "name", "aws_cloudwatch_event_bus": "name",
	"aws_iam_policy": "arn", "aws_sns_topic": "arn", "aws_secretsmanager_secret": "arn", "aws_sfn_state_machine": "arn",
	"aws_sqs_queue": "url", "aws_kms_key": "key_id",
}

// standardAttrs are always available on a resource, so splat expressions,
// whose attributes the traversal scan does not see, still evaluate.
var standardAttrs = []string{"arn", "id", "name", "bucket", "function_name", "url", "key_id", "stream_arn"}

type block struct {
	mode, typ, name string // mode: resource or data
	body            *hclsyntax.Body
	file            string
	line            int
	repeat          string // "", count or for_each
}

func (b *block) base() string {
	if b.mode == "data" {
		return "data." + b.typ + "." + b.name
	}
	return b.typ + "." + b.name
}

type instance struct {
	b      *block
	addr   string
	key    cty.Value
	each   cty.Value
	static map[string]cty.Value
}

type loader struct {
	dir, root string
	srcs      map[string][]byte
	vars      map[string]cty.Value
	localExpr map[string]hclsyntax.Expression
	locals    map[string]cty.Value
	blocks    []*block
	byBlock   map[*block][]*instance
	insts     []*instance
	refAttrs  map[string]map[string]bool
	modOuts   map[string]map[string]bool
	// deps holds, by block address, the addresses its expressions and
	// depends_on name; localDeps the same for locals.
	deps      map[string]map[string]bool
	localDeps map[string]map[string]bool
	funcs     map[string]function.Function
	region    string
	account   string
	notes     []string
	fctx      *hcl.EvalContext
}

// Load reads the module in dir and builds the model. root bounds the
// files that file() and templatefile() may read.
func Load(dir, root string) (*Model, error) {
	l := &loader{dir: dir, root: root, srcs: map[string][]byte{}, vars: map[string]cty.Value{}, localExpr: map[string]hclsyntax.Expression{},
		locals: map[string]cty.Value{}, byBlock: map[*block][]*instance{}, refAttrs: map[string]map[string]bool{}, modOuts: map[string]map[string]bool{},
		deps: map[string]map[string]bool{}, localDeps: map[string]map[string]bool{}}
	l.funcs = map[string]function.Function{}
	for k, f := range policy.Functions() {
		l.funcs[k] = f
	}
	l.funcs["file"], l.funcs["templatefile"] = l.fileFunc(), l.templateFunc()
	if err := l.parse(); err != nil {
		return nil, err
	}
	_ = l.evalLocals(l.ctx())
	l.region, l.account = l.where()
	l.expand()
	// Passes until no value changes: holes fill as names become known.
	for pass := 0; pass < 12; pass++ {
		changed := l.evalLocals(l.ctx())
		ctx := l.ctx()
		for _, in := range l.insts {
			if l.evalStatic(in, ctx) {
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return l.model(), nil
}

func (l *loader) parse() error {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return err
	}
	parser := hclparse.NewParser()
	var tfvars []string
	seen := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			continue
		}
		if name == "terraform.tfvars" || strings.HasSuffix(name, ".auto.tfvars") {
			tfvars = append(tfvars, name)
			continue
		}
		if !strings.HasSuffix(name, ".tf") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(l.dir, name))
		if err != nil {
			return err
		}
		f, diags := parser.ParseHCL(src, name)
		if diags.HasErrors() {
			return fmt.Errorf("%s: %s", name, diags.Error())
		}
		l.srcs[name] = src
		body := f.Body.(*hclsyntax.Body)
		l.collectRefs(body)
		for _, b := range body.Blocks {
			switch {
			case b.Type == "variable" && len(b.Labels) == 1:
				l.vars[b.Labels[0]] = variableValue(b)
			case b.Type == "locals":
				for n, a := range b.Body.Attributes {
					l.localExpr[n] = a.Expr
					l.localDeps[n] = addressesIn(a.Expr)
				}
			case (b.Type == "resource" || b.Type == "data") && len(b.Labels) == 2:
				blk := &block{mode: b.Type, typ: b.Labels[0], name: b.Labels[1], body: b.Body, file: name, line: b.TypeRange.Start.Line}
				// Terraform refuses a module that declares an address twice.
				if prev, dup := seen[blk.base()]; dup {
					return fmt.Errorf("%s:%d: %s is also declared in %s", name, blk.line, blk.base(), prev)
				}
				seen[blk.base()] = fmt.Sprintf("%s:%d", name, blk.line)
				l.deps[blk.base()] = addressesIn(b.Body)
				if _, ok := b.Body.Attributes["count"]; ok {
					blk.repeat = "count"
				} else if _, ok := b.Body.Attributes["for_each"]; ok {
					blk.repeat = "for_each"
				}
				l.blocks = append(l.blocks, blk)
			}
		}
	}
	// Variable files set values like -var-file would; later files win.
	sort.Slice(tfvars, func(i, j int) bool {
		return tfvars[i] == "terraform.tfvars" || tfvars[j] != "terraform.tfvars" && tfvars[i] < tfvars[j]
	})
	for _, name := range tfvars {
		src, err := os.ReadFile(filepath.Join(l.dir, name))
		if err != nil {
			continue
		}
		f, diags := parser.ParseHCL(src, name)
		if diags.HasErrors() {
			continue
		}
		attrs, _ := f.Body.JustAttributes()
		for n, a := range attrs {
			if _, declared := l.vars[n]; !declared {
				continue
			}
			if v, d := a.Expr.Value(nil); !d.HasErrors() && v.IsWhollyKnown() {
				l.vars[n] = v
			}
		}
	}
	return nil
}

// variableValue is a variable's default, or a hole for a string without
// one; values of other types stay unknown.
func variableValue(b *hclsyntax.Block) cty.Value {
	if a, ok := b.Body.Attributes["default"]; ok {
		if v, d := a.Expr.Value(nil); !d.HasErrors() && v.IsWhollyKnown() && !v.IsNull() {
			return v
		}
	}
	if a, ok := b.Body.Attributes["type"]; ok && hcl.ExprAsKeyword(a.Expr) != "string" {
		return cty.DynamicVal
	}
	return cty.StringVal(hole("var." + b.Labels[0]))
}

// collectRefs records which attributes of resources, data sources and
// module calls the configuration reads.
func (l *loader) collectRefs(body *hclsyntax.Body) {
	add := func(tr hcl.Traversal, extra string) {
		root := tr.RootName()
		attrAfter := func(from int) string {
			for _, step := range tr[from:] {
				if a, ok := step.(hcl.TraverseAttr); ok {
					return a.Name
				}
			}
			return extra
		}
		switch root {
		case "var", "local", "each", "count", "path", "terraform", "self":
			return
		case "module":
			if len(tr) >= 3 {
				m, ok1 := tr[1].(hcl.TraverseAttr)
				o, ok2 := tr[2].(hcl.TraverseAttr)
				if ok1 && ok2 {
					set(l.modOuts, m.Name, o.Name)
				}
			}
		case "data":
			if len(tr) >= 3 {
				t, ok1 := tr[1].(hcl.TraverseAttr)
				n, ok2 := tr[2].(hcl.TraverseAttr)
				if ok1 && ok2 {
					if a := attrAfter(3); a != "" {
						set(l.refAttrs, "data."+t.Name+"."+n.Name, a)
					}
				}
			}
		default:
			if len(tr) >= 2 {
				if n, ok := tr[1].(hcl.TraverseAttr); ok {
					if a := attrAfter(2); a != "" {
						set(l.refAttrs, root+"."+n.Name, a)
					}
				}
			}
		}
	}
	hclsyntax.VisitAll(body, func(n hclsyntax.Node) hcl.Diagnostics {
		switch e := n.(type) {
		case *hclsyntax.ScopeTraversalExpr:
			add(e.Traversal, "")
		case *hclsyntax.SplatExpr:
			if src, ok := e.Source.(*hclsyntax.ScopeTraversalExpr); ok {
				if each, ok := e.Each.(*hclsyntax.RelativeTraversalExpr); ok && len(each.Traversal) > 0 {
					if a, ok := each.Traversal[0].(hcl.TraverseAttr); ok {
						add(src.Traversal, a.Name)
					}
				}
			}
		case *hclsyntax.RelativeTraversalExpr:
			if ix, ok := e.Source.(*hclsyntax.IndexExpr); ok {
				if src, ok := ix.Collection.(*hclsyntax.ScopeTraversalExpr); ok && len(e.Traversal) > 0 {
					if a, ok := e.Traversal[0].(hcl.TraverseAttr); ok {
						add(src.Traversal, a.Name)
					}
				}
			}
		}
		return nil
	})
}

func set(m map[string]map[string]bool, k, v string) {
	if m[k] == nil {
		m[k] = map[string]bool{}
	}
	m[k][v] = true
}

// evalLocals evaluates the locals with what is known so far, again and
// again: a local resolved early may hold a hole that a later pass fills
// (an ARN built before the name was known). It says whether any changed.
func (l *loader) evalLocals(ctx *hcl.EvalContext) bool {
	changed := false
	for pass := 0; pass < 8; pass++ {
		progress := false
		for name, e := range l.localExpr {
			v, d := e.Value(ctx)
			if d.HasErrors() || !v.IsWhollyKnown() {
				continue
			}
			if old, ok := l.locals[name]; ok && old.RawEquals(v) {
				continue
			}
			l.locals[name] = v
			progress, changed = true, true
			ctx.Variables["local"] = cty.ObjectVal(l.localValues())
		}
		if !progress {
			break
		}
	}
	return changed
}

func (l *loader) localValues() map[string]cty.Value {
	out := map[string]cty.Value{}
	for name := range l.localExpr {
		out[name] = cty.DynamicVal
	}
	for name, v := range l.locals {
		out[name] = v
	}
	return out
}

// accountRE finds account ids in ARNs written in the code.
var accountRE = regexp.MustCompile(`arn:aws[a-z-]*:[a-z0-9-]+:[a-z0-9-]*:(\d{12}):`)

// where returns the region and the account: from the AWS provider
// block, else the account most ARNs in the code name, else holes.
func (l *loader) where() (string, string) {
	region, account := hole("region"), hole("account")
	ctx := l.ctx()
	names := make([]string, 0, len(l.srcs))
	for n := range l.srcs {
		names = append(names, n)
	}
	sort.Strings(names)
	parser := hclparse.NewParser()
	found := false
	for _, n := range names {
		f, _ := parser.ParseHCL(l.srcs[n], n)
		if f == nil {
			continue
		}
		for _, b := range f.Body.(*hclsyntax.Body).Blocks {
			if b.Type != "provider" || len(b.Labels) != 1 || b.Labels[0] != "aws" || found {
				continue
			}
			if _, aliased := b.Body.Attributes["alias"]; aliased {
				continue
			}
			found = true
			if a, ok := b.Body.Attributes["region"]; ok {
				if v, d := a.Expr.Value(ctx); !d.HasErrors() && v.IsKnown() && v.Type() == cty.String {
					region = v.AsString()
				}
			}
			if a, ok := b.Body.Attributes["allowed_account_ids"]; ok {
				if v, d := a.Expr.Value(ctx); !d.HasErrors() && v.IsWhollyKnown() {
					if ids, ok := stringList(v); ok && len(ids) > 0 {
						account = ids[0]
					}
				}
			}
		}
	}
	if HasHole(account) {
		count := map[string]int{}
		for _, n := range names {
			for _, m := range accountRE.FindAllStringSubmatch(string(l.srcs[n]), -1) {
				count[m[1]]++
			}
		}
		best := 0
		for id, c := range count {
			if c > best || c == best && id < account {
				account, best = id, c
			}
		}
	}
	return region, account
}

// expand makes the instances of each block: one, or one per count index
// or for_each key when they are known.
func (l *loader) expand() {
	ctx := l.ctx()
	for _, b := range l.blocks {
		var insts []*instance
		switch b.repeat {
		case "":
			insts = append(insts, &instance{b: b, addr: b.base(), key: cty.NilVal})
		case "count":
			n := 1
			v, d := b.body.Attributes["count"].Expr.Value(ctx)
			if !d.HasErrors() && v.IsKnown() && !v.IsNull() && v.Type() == cty.Number {
				var c int
				if err := gocty.FromCtyValue(v, &c); err == nil {
					n = min(c, 20)
				}
			} else {
				l.notes = append(l.notes, b.base()+": count is not known statically, simulated as one instance")
			}
			for i := 0; i < n; i++ {
				insts = append(insts, &instance{b: b, addr: fmt.Sprintf("%s[%d]", b.base(), i), key: cty.NumberIntVal(int64(i))})
			}
		case "for_each":
			v, d := b.body.Attributes["for_each"].Expr.Value(ctx)
			if d.HasErrors() || !v.IsWhollyKnown() || v.IsNull() || !v.CanIterateElements() {
				l.notes = append(l.notes, b.base()+": for_each is not known statically, not simulated")
				break
			}
			for it := v.ElementIterator(); it.Next(); {
				k, ev := it.Element()
				if v.Type().IsSetType() {
					k = ev
				}
				if k.Type() != cty.String {
					continue
				}
				insts = append(insts, &instance{b: b, addr: fmt.Sprintf("%s[%q]", b.base(), k.AsString()), key: k, each: ev})
			}
		}
		for _, in := range insts {
			in.static = map[string]cty.Value{}
		}
		l.byBlock[b] = insts
		l.insts = append(l.insts, insts...)
	}
}

// ctx is the evaluation context: variables, locals, and every resource,
// data source and module output with the values known so far.
func (l *loader) ctx() *hcl.EvalContext {
	vars := map[string]cty.Value{
		"var":       cty.ObjectVal(l.vars),
		"local":     cty.ObjectVal(l.localValues()),
		"path":      cty.ObjectVal(map[string]cty.Value{"module": cty.StringVal(l.dir), "root": cty.StringVal(l.dir), "cwd": cty.StringVal(l.dir)}),
		"terraform": cty.ObjectVal(map[string]cty.Value{"workspace": cty.StringVal(hole("terraform.workspace"))}),
	}
	resources := map[string]map[string]cty.Value{}
	datas := map[string]map[string]cty.Value{}
	for _, b := range l.blocks {
		target := resources
		if b.mode == "data" {
			target = datas
		}
		if target[b.typ] == nil {
			target[b.typ] = map[string]cty.Value{}
		}
		target[b.typ][b.name] = l.blockValue(b)
	}
	for typ, names := range resources {
		vars[typ] = cty.ObjectVal(names)
	}
	data := map[string]cty.Value{}
	for typ, names := range datas {
		data[typ] = cty.ObjectVal(names)
	}
	vars["data"] = cty.ObjectVal(data)
	mods := map[string]cty.Value{}
	for m, outs := range l.modOuts {
		o := map[string]cty.Value{}
		for out := range outs {
			o[out] = cty.StringVal(hole("module." + m + "." + out))
		}
		mods[m] = cty.ObjectVal(o)
	}
	vars["module"] = cty.ObjectVal(mods)
	return &hcl.EvalContext{Variables: vars, Functions: l.funcs}
}

func (l *loader) blockValue(b *block) cty.Value {
	insts, expanded := l.byBlock[b]
	if !expanded {
		return cty.DynamicVal
	}
	switch b.repeat {
	case "count":
		vals := make([]cty.Value, 0, len(insts))
		for _, in := range insts {
			vals = append(vals, l.object(in))
		}
		return cty.TupleVal(vals)
	case "for_each":
		if len(insts) == 0 {
			return cty.DynamicVal
		}
		m := map[string]cty.Value{}
		for _, in := range insts {
			m[in.key.AsString()] = l.object(in)
		}
		return cty.ObjectVal(m)
	}
	return l.object(insts[0])
}

// object is an instance's value: the arguments known statically, and for
// every attribute the configuration reads, its symbolic value.
func (l *loader) object(in *instance) cty.Value {
	attrs := map[string]cty.Value{}
	for _, a := range standardAttrs {
		attrs[a] = cty.StringVal(l.symbolic(in, a))
	}
	for a := range l.refAttrs[in.b.base()] {
		if s := l.symbolic(in, a); s != "" {
			attrs[a] = cty.StringVal(s)
		}
	}
	for a, v := range in.static {
		attrs[a] = v
	}
	if in.b.mode == "data" && in.b.typ == "aws_iam_policy_document" {
		if _, ok := in.static["json"]; !ok {
			attrs["json"], attrs["minified_json"] = cty.DynamicVal, cty.DynamicVal
		}
	}
	return cty.ObjectVal(attrs)
}

// stringOf returns a static string argument.
func (in *instance) stringOf(attr string) (string, bool) {
	v, ok := in.static[attr]
	if !ok || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
		return "", false
	}
	return v.AsString(), true
}

// name is the object's name, or a hole.
func (l *loader) name(in *instance) string {
	attr := "name"
	if a, ok := nameAttrs[in.b.typ]; ok {
		attr = a
	}
	if s, ok := in.stringOf(attr); ok {
		return s
	}
	return hole(in.addr + "." + attr)
}

// symbolic is an attribute's value as far as the configuration tells:
// static, built from the name, or a hole.
func (l *loader) symbolic(in *instance, attr string) string {
	if s, ok := in.stringOf(attr); ok {
		return s
	}
	if in.b.mode == "data" {
		switch {
		case in.b.typ == "aws_caller_identity" && attr == "account_id":
			return l.account
		case in.b.typ == "aws_region" && (attr == "name" || attr == "region" || attr == "id"):
			return l.region
		case in.b.typ == "aws_partition" && attr == "partition":
			return "aws"
		case in.b.typ == "aws_partition" && attr == "dns_suffix":
			return "amazonaws.com"
		}
		return hole(in.addr + "." + attr)
	}
	typ := in.b.typ
	nameAttr := "name"
	if a, ok := nameAttrs[typ]; ok {
		nameAttr = a
	}
	switch attr {
	case "arn":
		return l.arn(in)
	case "id":
		switch idIs[typ] {
		case "name":
			return l.name(in)
		case "arn":
			return l.arn(in)
		case "url":
			return l.symbolic(in, "url")
		case "key_id":
			return l.symbolic(in, "key_id")
		}
	case nameAttr:
		return l.name(in)
	case "url":
		if typ == "aws_sqs_queue" {
			return "https://sqs." + l.region + ".amazonaws.com/" + l.account + "/" + l.name(in)
		}
	case "stream_arn":
		if typ == "aws_dynamodb_table" {
			return l.arn(in) + "/stream/" + hole(in.addr+".stream_label")
		}
	case "invoke_arn":
		if typ == "aws_lambda_function" {
			return "arn:aws:apigateway:" + l.region + ":lambda:path/2015-03-31/functions/" + l.arn(in) + "/invocations"
		}
	}
	return hole(in.addr + "." + attr)
}

func (l *loader) arn(in *instance) string {
	if s, ok := in.stringOf("arn"); ok {
		return s
	}
	f, ok := arnFormats[in.b.typ]
	if !ok {
		return hole(in.addr + ".arn")
	}
	name := l.name(in)
	path, ok := in.stringOf("path")
	if !ok {
		path = "/"
	}
	slashName := "/" + name
	if strings.HasPrefix(name, "/") {
		slashName = name
	}
	return strings.NewReplacer("{region}", l.region, "{account}", l.account, "{path}", path, "{name}", name,
		"{slashname}", slashName, "{suffix}", hole(in.addr+".suffix"), "{key_id}", hole(in.addr+".key_id")).Replace(f)
}

func (l *loader) instanceCtx(in *instance, ctx *hcl.EvalContext) *hcl.EvalContext {
	if in.key == cty.NilVal {
		return ctx
	}
	c := ctx.NewChild()
	if in.b.repeat == "count" {
		c.Variables = map[string]cty.Value{"count": cty.ObjectVal(map[string]cty.Value{"index": in.key})}
	} else {
		c.Variables = map[string]cty.Value{"each": cty.ObjectVal(map[string]cty.Value{"key": in.key, "value": in.each})}
	}
	return c
}

// evalStatic evaluates an instance's arguments with what is known so
// far; a policy document also gets its JSON.
func (l *loader) evalStatic(in *instance, ctx *hcl.EvalContext) bool {
	c := l.instanceCtx(in, ctx)
	changed := false
	put := func(name string, v cty.Value) {
		if old, ok := in.static[name]; ok && old.RawEquals(v) {
			return
		}
		in.static[name] = v
		changed = true
	}
	for name, a := range in.b.body.Attributes {
		switch name {
		case "count", "for_each", "depends_on", "provider":
			continue
		}
		if v, d := a.Expr.Value(c); !d.HasErrors() && v.IsWhollyKnown() {
			put(name, v)
		}
	}
	if in.b.mode == "data" && in.b.typ == "aws_iam_policy_document" {
		if doc, ok := l.document(in.b.body, c); ok {
			put("json", cty.StringVal(doc))
			put("minified_json", cty.StringVal(doc))
		}
	}
	return changed
}

// scoped is a nested block with the context to evaluate it in.
type scoped struct {
	body *hclsyntax.Body
	ctx  *hcl.EvalContext
}

// blocksOf returns the nested blocks of a type, written out and from
// dynamic blocks; ok is false when a dynamic block's for_each is unknown.
func blocksOf(body *hclsyntax.Body, typ string, ctx *hcl.EvalContext) ([]scoped, bool) {
	var out []scoped
	for _, b := range body.Blocks {
		if b.Type == typ {
			out = append(out, scoped{b.Body, ctx})
			continue
		}
		if b.Type != "dynamic" || len(b.Labels) != 1 || b.Labels[0] != typ {
			continue
		}
		fe, ok := b.Body.Attributes["for_each"]
		if !ok {
			return nil, false
		}
		v, d := fe.Expr.Value(ctx)
		if d.HasErrors() || !v.IsWhollyKnown() || v.IsNull() || !v.CanIterateElements() {
			return nil, false
		}
		iter := typ
		if a, ok := b.Body.Attributes["iterator"]; ok {
			iter = hcl.ExprAsKeyword(a.Expr)
		}
		var content *hclsyntax.Body
		for _, nb := range b.Body.Blocks {
			if nb.Type == "content" {
				content = nb.Body
			}
		}
		if content == nil {
			continue
		}
		for it := v.ElementIterator(); it.Next(); {
			k, ev := it.Element()
			c := ctx.NewChild()
			c.Variables = map[string]cty.Value{iter: cty.ObjectVal(map[string]cty.Value{"key": k, "value": ev})}
			out = append(out, scoped{content, c})
		}
	}
	return out, true
}

// document builds the JSON of an aws_iam_policy_document as the provider
// would, from source documents, statements and override documents.
func (l *loader) document(body *hclsyntax.Body, ctx *hcl.EvalContext) (string, bool) {
	docs := func(attr string) ([]map[string]any, bool) {
		a, ok := body.Attributes[attr]
		if !ok {
			return nil, true
		}
		v, d := a.Expr.Value(ctx)
		if d.HasErrors() || !v.IsWhollyKnown() {
			return nil, false
		}
		list, ok := stringList(v)
		if !ok {
			return nil, false
		}
		var out []map[string]any
		for _, text := range list {
			var doc struct {
				Statement json.RawMessage
			}
			if json.Unmarshal([]byte(text), &doc) != nil {
				return nil, false
			}
			var sts []map[string]any
			if json.Unmarshal(doc.Statement, &sts) != nil {
				var one map[string]any
				if json.Unmarshal(doc.Statement, &one) != nil {
					return nil, false
				}
				sts = []map[string]any{one}
			}
			out = append(out, sts...)
		}
		return out, true
	}
	statements, ok := docs("source_policy_documents")
	if !ok {
		return "", false
	}
	blocks, ok := blocksOf(body, "statement", ctx)
	if !ok {
		return "", false
	}
	for _, sb := range blocks {
		st := map[string]any{"Effect": "Allow"}
		for attr, key := range map[string]string{"sid": "Sid", "effect": "Effect"} {
			if a, ok := sb.body.Attributes[attr]; ok {
				v, d := a.Expr.Value(sb.ctx)
				if d.HasErrors() || !v.IsKnown() || v.Type() != cty.String {
					return "", false
				}
				if !v.IsNull() {
					st[key] = v.AsString()
				}
			}
		}
		for attr, key := range map[string]string{"actions": "Action", "not_actions": "NotAction", "resources": "Resource", "not_resources": "NotResource"} {
			if a, ok := sb.body.Attributes[attr]; ok {
				v, d := a.Expr.Value(sb.ctx)
				if d.HasErrors() || !v.IsWhollyKnown() {
					return "", false
				}
				list, ok := stringList(v)
				if !ok {
					return "", false
				}
				// The data source writes IAM policy variables as &{...}
				// so that Terraform leaves them alone.
				for i, item := range list {
					list[i] = strings.ReplaceAll(item, "&{", "${")
				}
				st[key] = list
			}
		}
		for typ, key := range map[string]string{"principals": "Principal", "not_principals": "NotPrincipal"} {
			pbs, ok := blocksOf(sb.body, typ, sb.ctx)
			if !ok {
				return "", false
			}
			if len(pbs) == 0 {
				continue
			}
			p := map[string]any{}
			for _, pb := range pbs {
				t, ok1 := attrString(pb, "type")
				ids, ok2 := attrStrings(pb, "identifiers")
				if !ok1 || !ok2 {
					return "", false
				}
				prev, _ := p[t].([]string)
				p[t] = append(prev, ids...)
			}
			if ids, ok := p["*"].([]string); ok && len(p) == 1 && len(ids) == 1 && ids[0] == "*" {
				st[key] = "*"
			} else {
				st[key] = p
			}
		}
		cbs, ok := blocksOf(sb.body, "condition", sb.ctx)
		if !ok {
			return "", false
		}
		if len(cbs) > 0 {
			cond := map[string]map[string][]string{}
			for _, cb := range cbs {
				test, ok1 := attrString(cb, "test")
				variable, ok2 := attrString(cb, "variable")
				values, ok3 := attrStrings(cb, "values")
				if !ok1 || !ok2 || !ok3 {
					return "", false
				}
				if cond[test] == nil {
					cond[test] = map[string][]string{}
				}
				cond[test][variable] = append(cond[test][variable], values...)
			}
			st["Condition"] = cond
		}
		statements = append(statements, st)
	}
	overrides, ok := docs("override_policy_documents")
	if !ok {
		return "", false
	}
	for _, o := range overrides {
		sid, _ := o["Sid"].(string)
		replaced := false
		for i, s := range statements {
			if s2, _ := s["Sid"].(string); sid != "" && s2 == sid {
				statements[i], replaced = o, true
			}
		}
		if !replaced {
			statements = append(statements, o)
		}
	}
	data, err := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": statements})
	return string(data), err == nil
}

func attrString(sb scoped, name string) (string, bool) {
	a, ok := sb.body.Attributes[name]
	if !ok {
		return "", false
	}
	v, d := a.Expr.Value(sb.ctx)
	if d.HasErrors() || !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
		return "", false
	}
	return v.AsString(), true
}

func attrStrings(sb scoped, name string) ([]string, bool) {
	a, ok := sb.body.Attributes[name]
	if !ok {
		return nil, false
	}
	v, d := a.Expr.Value(sb.ctx)
	if d.HasErrors() || !v.IsWhollyKnown() {
		return nil, false
	}
	return stringList(v)
}

// stringList reads a string, or a list, set or tuple of strings.
func stringList(v cty.Value) ([]string, bool) {
	if v.IsNull() {
		return nil, true
	}
	if v.Type() == cty.String {
		return []string{v.AsString()}, true
	}
	if !v.CanIterateElements() {
		return nil, false
	}
	var out []string
	for it := v.ElementIterator(); it.Next(); {
		_, ev := it.Element()
		if ev.IsNull() || ev.Type() != cty.String {
			return nil, false
		}
		out = append(out, ev.AsString())
	}
	return out, true
}

// inside reports whether path lies under root.
func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (l *loader) read(path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(l.dir, path)
	}
	path = filepath.Clean(path)
	if !inside(l.root, path) {
		return "", fmt.Errorf("%s is outside the project", path)
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return "", fmt.Errorf("cannot read %s", path)
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

func (l *loader) fileFunc() function.Function {
	return function.New(&function.Spec{
		Params: []function.Parameter{{Name: "path", Type: cty.String}},
		Type:   function.StaticReturnType(cty.String),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			s, err := l.read(args[0].AsString())
			if err != nil {
				return cty.NilVal, err
			}
			return cty.StringVal(s), nil
		},
	})
}

func (l *loader) templateFunc() function.Function {
	return function.New(&function.Spec{
		Params: []function.Parameter{{Name: "path", Type: cty.String}, {Name: "vars", Type: cty.DynamicPseudoType}},
		Type:   function.StaticReturnType(cty.String),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			s, err := l.read(args[0].AsString())
			if err != nil {
				return cty.NilVal, err
			}
			expr, diags := hclsyntax.ParseTemplate([]byte(s), args[0].AsString(), hcl.InitialPos)
			if diags.HasErrors() {
				return cty.NilVal, diags
			}
			vars := map[string]cty.Value{}
			if v := args[1]; v.IsKnown() && !v.IsNull() && v.CanIterateElements() {
				for it := v.ElementIterator(); it.Next(); {
					k, ev := it.Element()
					if k.Type() == cty.String {
						vars[k.AsString()] = ev
					}
				}
			}
			out, diags := expr.Value(&hcl.EvalContext{Variables: vars, Functions: l.funcs})
			if diags.HasErrors() {
				return cty.NilVal, diags
			}
			if !out.IsKnown() || out.Type() != cty.String {
				return cty.UnknownVal(cty.String), nil
			}
			return out, nil
		},
	})
}

// finalCtx is the evaluation context after the last pass.
func (l *loader) finalCtx() *hcl.EvalContext {
	if l.fctx == nil {
		l.fctx = l.ctx()
	}
	return l.fctx
}

func (l *loader) instance(addr string) *instance {
	for _, in := range l.insts {
		if in.addr == addr {
			return in
		}
	}
	return nil
}

// nested evaluates an argument of the first nested block of a type; set
// says whether the argument is written at all.
func (l *loader) nested(addr, block, attr string) (v cty.Value, known, set bool) {
	in := l.instance(addr)
	if in == nil {
		return cty.NilVal, false, false
	}
	blocks, ok := blocksOf(in.b.body, block, l.instanceCtx(in, l.finalCtx()))
	if !ok || len(blocks) == 0 {
		return cty.NilVal, false, false
	}
	a, ok := blocks[0].body.Attributes[attr]
	if !ok {
		return cty.NilVal, false, false
	}
	v, d := a.Expr.Value(blocks[0].ctx)
	if d.HasErrors() || !v.IsWhollyKnown() {
		return cty.NilVal, false, true
	}
	return v, !v.IsNull(), true
}

func (l *loader) nestedString(addr, block, attr string) (string, bool) {
	v, known, _ := l.nested(addr, block, attr)
	if !known || v.Type() != cty.String {
		return "", false
	}
	return v.AsString(), true
}

// nestedList reads a list argument of a nested block; a list written but
// not known statically counts as one with elements.
func (l *loader) nestedList(addr, block, attr string) ([]string, bool) {
	v, known, set := l.nested(addr, block, attr)
	if !set {
		return nil, false
	}
	if !known {
		return []string{hole(addr + "." + block + "." + attr)}, true
	}
	return stringList(v)
}

// symbolicOf is symbolic for an instance by address.
func (l *loader) symbolicOf(addr, attr string) string {
	in := l.instance(addr)
	if in == nil {
		return ""
	}
	return l.symbolic(in, attr)
}

// nestedAll evaluates an argument in every nested block of a type and
// returns the known string values.
func (l *loader) nestedAll(addr, block, attr string) []string {
	in := l.instance(addr)
	if in == nil {
		return nil
	}
	blocks, ok := blocksOf(in.b.body, block, l.instanceCtx(in, l.finalCtx()))
	if !ok {
		return nil
	}
	var out []string
	for _, b := range blocks {
		if s, ok := attrString(b, attr); ok {
			out = append(out, s)
		}
	}
	return out
}

// addressesIn names the resources, data sources, module calls and locals
// a body or expression refers to (locals as local.NAME).
func addressesIn(n hclsyntax.Node) map[string]bool {
	out := map[string]bool{}
	hclsyntax.VisitAll(n, func(node hclsyntax.Node) hcl.Diagnostics {
		e, ok := node.(*hclsyntax.ScopeTraversalExpr)
		if !ok || len(e.Traversal) < 2 {
			return nil
		}
		root := e.Traversal.RootName()
		second, ok := e.Traversal[1].(hcl.TraverseAttr)
		if !ok {
			return nil
		}
		switch root {
		case "var", "each", "count", "path", "terraform", "self":
		case "local":
			out["local."+second.Name] = true
		case "module":
			out["module."+second.Name] = true
		case "data":
			if len(e.Traversal) >= 3 {
				if third, ok := e.Traversal[2].(hcl.TraverseAttr); ok {
					out["data."+second.Name+"."+third.Name] = true
				}
			}
		default:
			out[root+"."+second.Name] = true
		}
		return nil
	})
	return out
}

// dependsOn says whether a block depends on another, directly or
// through other blocks and locals: Terraform orders them then.
func (l *loader) dependsOn(from, to string) bool {
	seen := map[string]bool{}
	queue := []string{from}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		next := l.deps[cur]
		if name, ok := strings.CutPrefix(cur, "local."); ok {
			next = l.localDeps[name]
		}
		for d := range next {
			if d == to {
				return true
			}
			queue = append(queue, d)
		}
	}
	return false
}

// nestedBlocks evaluates the arguments of every nested block of a type;
// arguments not known statically are left out.
func (l *loader) nestedBlocks(addr, block string) ([]map[string]cty.Value, bool) {
	in := l.instance(addr)
	if in == nil {
		return nil, false
	}
	blocks, ok := blocksOf(in.b.body, block, l.instanceCtx(in, l.finalCtx()))
	if !ok {
		return nil, false
	}
	var out []map[string]cty.Value
	for _, b := range blocks {
		vals := map[string]cty.Value{}
		for name, a := range b.body.Attributes {
			if v, d := a.Expr.Value(b.ctx); !d.HasErrors() && v.IsWhollyKnown() {
				vals[name] = v
			}
		}
		out = append(out, vals)
	}
	return out, true
}
