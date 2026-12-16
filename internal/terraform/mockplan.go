package terraform

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// MockPlanResult is the outcome of a plan with mocked providers.
type MockPlanResult struct {
	// Ran is false when the plan could not be attempted (init failed or
	// a required variable needs a real value).
	Ran    bool
	Passed bool
	// Errors are the Terraform errors of a failed plan.
	Errors []string
	// Skipped explains why the plan did not run.
	Skipped string
}

const mockTestFile = "zz_terrafy_mock_plan.tftest.hcl"

// MockPlan plans a module offline: every provider is replaced by a
// mock_provider in a generated terraform test, so no credentials and no
// cloud are needed. It runs on a copy of the project; required variables
// get placeholder values that fit their type and name.
func MockPlan(ctx context.Context, r *Runner, projectRoot, moduleDir string, m *Module) MockPlanResult {
	if m.Imports > 0 {
		// Terraform cannot import from a mock provider.
		return MockPlanResult{Skipped: "import blocks need the real provider"}
	}
	mw, skipped := prepareMock(ctx, r, projectRoot, moduleDir, m)
	if mw == nil {
		return MockPlanResult{Skipped: skipped}
	}
	defer os.RemoveAll(mw.work)
	dir, extra := mw.dir, mw.extra
	test, err := mockTest(m, nil, extra...)
	if err != nil {
		return MockPlanResult{Skipped: err.Error()}
	}
	if err := os.WriteFile(filepath.Join(dir, mockTestFile), []byte(test), 0o644); err != nil {
		return MockPlanResult{Skipped: err.Error()}
	}
	out, err := r.Run(ctx, dir, []string{"test", "-no-color", "-filter=" + mockTestFile}, RunOptions{})
	if err != nil && out == nil {
		return MockPlanResult{Skipped: err.Error()}
	}
	text := out.Combined()
	res := MockPlanResult{Ran: true}
	if out.ExitCode == 0 && strings.Contains(text, "1 passed, 0 failed") {
		res.Passed = true
		return res
	}
	res.Errors = errorBlocks(text)
	// A placeholder that a variable's validation rejects says nothing
	// about the configuration.
	for _, e := range res.Errors {
		if strings.Contains(e, "Invalid value for variable") {
			return MockPlanResult{Skipped: "a required variable needs a real value: " + oneLineOf(e, 160)}
		}
	}
	if len(res.Errors) == 0 {
		res.Errors = []string{oneLineOf(lastLinesOf(text, 4), 300)}
	}
	return res
}

// mockWork is a copy of a project prepared for a plan with every provider
// mocked: initialized, with the providers of called modules declared in
// the module's root so that mock_provider blocks replace them too.
type mockWork struct {
	work, dir string
	extra     []string
}

// prepareMock copies the project, initializes the module's copy and
// declares the providers that only called modules require. On failure it
// returns why; the caller removes mw.work when done.
func prepareMock(ctx context.Context, r *Runner, projectRoot, moduleDir string, m *Module) (*mockWork, string) {
	work, err := os.MkdirTemp("", "terrafy-mockplan-")
	if err != nil {
		return nil, err.Error()
	}
	if err := copyConfig(projectRoot, work); err != nil {
		os.RemoveAll(work)
		return nil, "copy: " + err.Error()
	}
	rel, err := filepath.Rel(projectRoot, moduleDir)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = "."
	}
	dir := filepath.Join(work, rel)
	if out, err := r.InitScratch(ctx, dir, nil); err != nil || out.ExitCode != 0 {
		msg := "init failed"
		if out != nil {
			msg += ": " + firstErrorLine(out.Combined())
		}
		os.RemoveAll(work)
		return nil, msg
	}
	// Every provider of the configuration is mocked, those of child,
	// registry and git modules too, which only the lock file names after
	// init: an unmocked external provider would run its program at plan
	// time, and a cloud provider would call the API with real credentials.
	// A mock_provider only replaces a provider the root module declares
	// (Terraform 1.13): one that only a called module requires would run
	// for real. Declare those in the copy's root.
	locked := ReadLockFile(filepath.Join(dir, ".terraform.lock.hcl"))
	declared := map[string]string{}
	for name, req := range m.RequiredProviders {
		declared[FullAddress(req.Source)] = name
	}
	var extra []string
	var decl strings.Builder
	addrs := make([]string, 0, len(locked))
	for addr := range locked {
		addrs = append(addrs, FullAddress(addr))
	}
	sort.Strings(addrs)
	for _, addr := range addrs {
		if _, ok := declared[addr]; ok {
			continue
		}
		local := addr[strings.LastIndex(addr, "/")+1:]
		if req, taken := m.RequiredProviders[local]; taken && FullAddress(req.Source) != addr {
			os.RemoveAll(work)
			return nil, "a called module needs " + addr + ", whose name the root module uses for another provider"
		}
		fmt.Fprintf(&decl, "    %s = { source = %q }\n", local, addr)
		extra = append(extra, addr)
	}
	if decl.Len() > 0 {
		text := "# Written by Terrafy so the mocked plan also mocks the providers of called modules.\nterraform {\n  required_providers {\n" + decl.String() + "  }\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "zz_terrafy_mock_providers.tf"), []byte(text), 0o644); err != nil {
			os.RemoveAll(work)
			return nil, err.Error()
		}
	}
	return &mockWork{work: work, dir: dir, extra: extra}, ""
}

// mockTest renders the generated test file; vars are HCL values for
// variables (others that need a value get placeholders), extra lists more
// provider addresses to mock (those of called modules).
func mockTest(m *Module, vars map[string]string, extra ...string) (string, error) {
	var b strings.Builder
	b.WriteString("# Written by Terrafy for an offline plan with mocked providers.\n")
	providers := map[string]bool{}
	for _, src := range append(moduleProviders(m), extra...) {
		src = FullAddress(src)
		local := src[strings.LastIndex(src, "/")+1:]
		for name, req := range m.RequiredProviders {
			if FullAddress(req.Source) == src {
				local = name
			}
		}
		providers[local] = true
	}
	var names []string
	for p := range providers {
		names = append(names, p)
	}
	sort.Strings(names)
	defaults := mockDefaults(m)
	body := func(local string) string {
		var mb strings.Builder
		var keys []string
		for k := range defaults {
			if strings.HasPrefix(strings.SplitN(k, " ", 2)[1], local+"_") {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			kind, typ, _ := strings.Cut(k, " ")
			fmt.Fprintf(&mb, "  mock_%s %q {\n    defaults = {\n", kind, typ)
			var attrs []string
			for a := range defaults[k] {
				attrs = append(attrs, a)
			}
			sort.Strings(attrs)
			for _, a := range attrs {
				fmt.Fprintf(&mb, "      %s = %s\n", a, defaults[k][a])
			}
			mb.WriteString("    }\n  }\n")
		}
		return mb.String()
	}
	for _, p := range names {
		fmt.Fprintf(&b, "mock_provider %q {\n%s}\n", p, body(p))
	}
	for _, cfg := range m.ProviderConfigs {
		if i := strings.IndexByte(cfg, '.'); i > 0 && providers[cfg[:i]] {
			fmt.Fprintf(&b, "mock_provider %q {\n  alias = %q\n%s}\n", cfg[:i], cfg[i+1:], body(cfg[:i]))
		}
	}
	b.WriteString("\nrun \"terrafy_mock_plan\" {\n  command = plan\n")
	values := map[string]string{}
	for _, v := range m.Variables {
		if !v.HasDefault {
			values[v.Name] = placeholder(v.Name, v.Type)
		}
	}
	for name, v := range vars {
		values[name] = v
	}
	if len(values) > 0 {
		names := make([]string, 0, len(values))
		for name := range values {
			names = append(names, name)
		}
		sort.Strings(names)
		b.WriteString("  variables {\n")
		for _, name := range names {
			fmt.Fprintf(&b, "    %s = %s\n", name, values[name])
		}
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")
	return b.String(), nil
}

// placeholder returns an HCL value that fits a variable's type and,
// where the name says what it holds, looks like a real value.
func placeholder(name, typ string) string {
	t := cty.DynamicPseudoType
	if typ != "" {
		if expr, diags := hclsyntax.ParseExpression([]byte(typ), "type.hcl", hcl.Pos{Line: 1, Column: 1}); !diags.HasErrors() {
			if ty, diags := typeexpr.TypeConstraint(expr); !diags.HasErrors() {
				t = ty
			}
		}
	}
	return valueFor(strings.ToLower(name), t)
}

func valueFor(name string, t cty.Type) string {
	switch {
	case t == cty.Number:
		return "1"
	case t == cty.Bool:
		return "false"
	case t.IsListType() || t.IsSetType() || t.IsTupleType():
		elem := cty.String
		if t.IsListType() || t.IsSetType() {
			elem = t.ElementType()
		}
		return "[" + valueFor(singular(name), elem) + "]"
	case t.IsMapType():
		return "{ mock = " + valueFor(name, t.ElementType()) + " }"
	case t.IsObjectType():
		attrs := t.AttributeTypes()
		var keys []string
		for k := range attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, k+" = "+valueFor(strings.ToLower(k), attrs[k]))
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	}
	return fmt.Sprintf("%q", stringFor(name))
}

// mockSSHKey is a real ed25519 public key (its private half was thrown
// away): providers decode keys during plan, so a fake one fails.
const mockSSHKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIG7F7Y6tTKqmLfPyu0LlQyBiM8paBbo+KODYPt8CxOgN terrafy-mock"

var nameHints = []struct {
	re    *regexp.Regexp
	value string
}{
	{regexp.MustCompile(`cidr`), "10.0.0.0/16"},
	{regexp.MustCompile(`ssh.*key|public_key`), mockSSHKey},
	{regexp.MustCompile(`email`), "mock@example.com"},
	{regexp.MustCompile(`arn`), "arn:aws:iam::123456789012:role/mock"},
	{regexp.MustCompile(`vpc_id`), "vpc-0123456789abcdef0"},
	{regexp.MustCompile(`subnet`), "subnet-0123456789abcdef0"},
	{regexp.MustCompile(`security_group|sg_id`), "sg-0123456789abcdef0"},
	{regexp.MustCompile(`ami`), "ami-0123456789abcdef0"},
	{regexp.MustCompile(`account_id`), "123456789012"},
	{regexp.MustCompile(`(^|_)(vpc_)?network(_id|_self_link|_name)?$`), "projects/mock-project-123456/global/networks/mock"},
	{regexp.MustCompile(`project`), "mock-project-123456"},
	{regexp.MustCompile(`subscription`), "00000000-0000-0000-0000-000000000000"},
	{regexp.MustCompile(`tenant`), "00000000-0000-0000-0000-000000000000"},
	// Azure and Entra IDs are UUIDs, and variables often validate that.
	{regexp.MustCompile(`object_id|principal_id|client_id|app_id|application_id|guid|uuid`), "00000000-0000-0000-0000-000000000000"},
	{regexp.MustCompile(`(^|_)ip(_address)?$|ip_address`), "10.0.0.10"},
	{regexp.MustCompile(`location`), "westeurope"},
	{regexp.MustCompile(`zone`), "europe-west3-a"},
	{regexp.MustCompile(`region`), "eu-central-1"},
	{regexp.MustCompile(`domain|hostname|fqdn`), "mock.example.com"},
	{regexp.MustCompile(`url|endpoint`), "https://mock.example.com"},
	{regexp.MustCompile(`image`), "registry.example.com/mock:1.0"},
	{regexp.MustCompile(`env`), "dev"},
}

func stringFor(name string) string {
	for _, h := range nameHints {
		if h.re.MatchString(name) {
			return h.value
		}
	}
	return "mock"
}

func singular(name string) string {
	switch {
	case strings.HasSuffix(name, "ies"):
		return strings.TrimSuffix(name, "ies") + "y"
	case strings.HasSuffix(name, "s"):
		return strings.TrimSuffix(name, "s")
	}
	return name
}

// copyConfig mirrors a project for a validate or plan that must not touch
// it. Terraform's own files are copied (Terrafy adds override and test
// files next to them, and init writes .terraform into the copy); every
// other file is linked, so file(), templatefile() and filebase64sha256()
// find templates, policies and archives of any name and size. Nothing in
// the copy is written: validate and plan only read. State files and the
// directories of Terraform, git and Terrafy stay out.
func copyConfig(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(src, path)
		if d.IsDir() {
			switch d.Name() {
			case ".terraform", ".git", ".terrafy", "node_modules", ".terragrunt-cache":
				if path != src {
					return filepath.SkipDir
				}
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		name := d.Name()
		if strings.Contains(name, ".tfstate") || !d.Type().IsRegular() {
			return nil
		}
		target := filepath.Join(dst, rel)
		if !terraformFile(name) {
			if abs, err := filepath.Abs(path); err == nil && os.Symlink(abs, target) == nil {
				return nil
			}
		}
		if info, err := d.Info(); err != nil || info.Size() > 50<<20 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// CopyProject copies the Terraform files of a project into dst and links
// the others (templates, policies, archives), as validate and offline
// plans of a copy need them. State files and the directories of
// Terraform, git and Terrafy stay out.
func CopyProject(src, dst string) error { return copyConfig(src, dst) }

// terraformFile reports whether Terraform reads a file as configuration.
func terraformFile(name string) bool {
	for _, suffix := range []string{".tf", ".tf.json", ".tfvars", ".tfvars.json", ".tftest.hcl", ".tftest.json", ".tfmock.hcl", ".tfmock.json"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return name == ".terraform.lock.hcl"
}

var errorStartRE = regexp.MustCompile(`(?m)^│?\s*Error: `)

// errorBlocks extracts each "Error: ..." with its location, the values
// Terraform shows for the expression and its explanation, as one line:
// "net.tf line 84, ...: Invalid for_each argument: local.azs is a list of
// string; The given "for_each" argument value is unsuitable: ...".
func errorBlocks(text string) []string {
	var out []string
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if !errorStartRE.MatchString(l) {
			continue
		}
		msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(l, "│")), "Error: "))
		where := ""
		var parts []string
		for j := i + 1; j < len(lines) && j < i+25; j++ {
			d := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[j]), "│"))
			if strings.HasPrefix(d, "Error:") || strings.HasPrefix(d, "╵") || strings.HasPrefix(d, "Warning:") {
				break
			}
			switch {
			case d == "" || strings.HasPrefix(d, "─") || strings.HasPrefix(d, "├") || strings.HasPrefix(d, "╷"):
			case strings.HasPrefix(d, "on "):
				if where == "" {
					where = strings.TrimSuffix(strings.TrimPrefix(d, "on "), ":")
				}
			case strings.HasPrefix(d, "with "), sourceLineRE.MatchString(d):
			default:
				parts = append(parts, strings.TrimSpace(strings.TrimPrefix(d, "│")))
			}
		}
		if len(parts) > 0 {
			msg += ": " + strings.Join(parts, " ")
		}
		if where != "" {
			msg = where + ": " + msg
		}
		out = append(out, oneLineOf(msg, 400))
	}
	return out
}

// sourceLineRE matches the source excerpt lines of a diagnostic ("84:   for_each = ...").
var sourceLineRE = regexp.MustCompile(`^\d+:`)

func firstErrorLine(text string) string {
	if es := errorBlocks(text); len(es) > 0 {
		return es[0]
	}
	return oneLineOf(lastLinesOf(text, 3), 200)
}

func oneLineOf(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:n] + "…"
	}
	return s
}

func lastLinesOf(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// mockDefaults gives format-sensitive attributes that the configuration
// reads from other resources and data sources a value of the right shape.
// A mock provider fills computed attributes with random strings, and
// providers validate some arguments during plan: a CIDR block read from
// data.aws_vpc, or a role ARN passed to a Lambda function, then fails with
// "Invalid Attribute Value" although the configuration is fine. Keys are
// "resource <type>" or "data <type>", values HCL literals.
func mockDefaults(m *Module) map[string]map[string]string {
	return mockDefaultsWith(m, mockFormatValue)
}

// testMockValue is mockFormatValue plus values that only look real (EC2
// ids, domain names, endpoints): tests read them in outputs and asserts.
func testMockValue(typ, attr string) string {
	if v := mockFormatValue(typ, attr); v != "" {
		return v
	}
	if strings.HasPrefix(typ, "aws_") {
		return awsLookValue(typ, strings.ToLower(attr))
	}
	return ""
}

// MockData renders, per provider local name, a .tfmock.hcl file with
// plausible values for the attributes the module reads from its resources
// and data sources: ARNs of the right service, valid policy JSON, CIDR
// blocks, ids and domain names. A test's mock_provider points at it with
// source; without it, a mock provider's random strings fail the checks
// providers run during plan.
func MockData(m *Module) map[string]string {
	defaults := mockDefaultsWith(m, testMockValue)
	by := map[string][]string{}
	for k := range defaults {
		kind, typ, _ := strings.Cut(k, " ")
		local := typ[:strings.IndexByte(typ+"_", '_')]
		_ = kind
		by[local] = append(by[local], k)
	}
	out := map[string]string{}
	for local, keys := range by {
		sort.Strings(keys)
		var b strings.Builder
		b.WriteString("# Written by Terrafy: plausible values for what the module reads, so mocked\n# plans pass the checks the provider runs. Edit freely.\n")
		for _, k := range keys {
			kind, typ, _ := strings.Cut(k, " ")
			fmt.Fprintf(&b, "\nmock_%s %q {\n  defaults = {\n", kind, typ)
			var attrs []string
			for a := range defaults[k] {
				attrs = append(attrs, a)
			}
			sort.Strings(attrs)
			for _, a := range attrs {
				fmt.Fprintf(&b, "    %s = %s\n", a, defaults[k][a])
			}
			b.WriteString("  }\n}\n")
		}
		out[local] = b.String()
	}
	return out
}

func mockDefaultsWith(m *Module, value func(typ, attr string) string) map[string]map[string]string {
	out := map[string]map[string]string{}
	add := func(kind, typ, attr string) {
		v := value(typ, attr)
		if v == "" {
			return
		}
		k := kind + " " + typ
		if out[k] == nil {
			out[k] = map[string]string{}
		}
		out[k][attr] = v
	}
	for _, f := range m.Files {
		src, err := os.ReadFile(filepath.Join(m.Dir, f))
		if err != nil {
			if src, err = os.ReadFile(f); err != nil {
				continue
			}
		}
		file, diags := hclsyntax.ParseConfig(src, f, hcl.Pos{Line: 1, Column: 1})
		if diags.HasErrors() {
			continue
		}
		_ = hclsyntax.VisitAll(file.Body.(*hclsyntax.Body), func(n hclsyntax.Node) hcl.Diagnostics {
			ste, ok := n.(*hclsyntax.ScopeTraversalExpr)
			if !ok {
				return nil
			}
			var names []string
			for _, step := range ste.Traversal {
				switch t := step.(type) {
				case hcl.TraverseRoot:
					names = append(names, t.Name)
				case hcl.TraverseAttr:
					names = append(names, t.Name)
				}
			}
			switch {
			case len(names) >= 4 && names[0] == "data":
				add("data", names[1], names[3])
			case len(names) >= 3 && strings.Contains(names[0], "_") && names[0] != "data":
				add("resource", names[0], names[2])
			}
			return nil
		})
	}
	return out
}

// mockFormatValue returns a plausible literal for attributes whose format
// providers check, or "" when the random mock value is fine.
func mockFormatValue(typ, attr string) string {
	a := strings.ToLower(attr)
	aws := strings.HasPrefix(typ, "aws_")
	switch {
	case strings.Contains(a, "ipv6") && strings.Contains(a, "cidr"):
		return `"2001:db8::/56"`
	case strings.Contains(a, "cidr"):
		return `"10.0.0.0/16"`
	case aws && awsCheckedValue(typ, a) != "":
		return awsCheckedValue(typ, a)
	case a == "private_ip" || a == "public_ip" || strings.HasSuffix(a, "_ip_address") || a == "ip_address":
		return `"10.0.0.10"`
	case aws && a == "account_id":
		return `"123456789012"`
	case aws && a == "partition":
		return `"aws"`
	case aws && a == "dns_suffix":
		return `"amazonaws.com"`
	case typ == "aws_region" && (a == "name" || a == "region" || a == "id"):
		return `"us-east-1"`
	case a == "json" || a == "minified_json" || (strings.HasSuffix(typ, "_policy_document") && strings.Contains(a, "policy")):
		return `"{\"Version\":\"2012-10-17\",\"Statement\":[]}"`
	case typ == "aws_availability_zones" && a == "names":
		return `["us-east-1a", "us-east-1b", "us-east-1c"]`
	case typ == "aws_availability_zones" && a == "zone_ids":
		return `["use1-az1", "use1-az2", "use1-az3"]`
	case typ == "aws_subnets" && a == "ids":
		return `["subnet-0123456789abcdef0", "subnet-0123456789abcdef1"]`
	case typ == "aws_security_groups" && a == "ids":
		return `["sg-0123456789abcdef0", "sg-0123456789abcdef1"]`
	case typ == "aws_vpcs" && a == "ids":
		return `["vpc-0123456789abcdef0", "vpc-0123456789abcdef1"]`
	case aws && a == "ids":
		return `["mock-0123456789abcdef0", "mock-0123456789abcdef1"]`
	case a == "public_key_openssh" || a == "public_key":
		return "\"" + mockSSHKey + "\""
	case typ == "google_compute_network" && (a == "id" || a == "self_link"):
		return `"projects/mock-project-123456/global/networks/mock"`
	case typ == "google_compute_subnetwork" && (a == "id" || a == "self_link"):
		return `"projects/mock-project-123456/regions/us-central1/subnetworks/mock"`
	case a == "tenant_id" || a == "object_id" || a == "client_id" || a == "subscription_id" || a == "principal_id" ||
		strings.HasSuffix(a, "_guid") || strings.HasSuffix(a, "_uuid"):
		return `"00000000-0000-0000-0000-000000000000"`
	}
	return ""
}
