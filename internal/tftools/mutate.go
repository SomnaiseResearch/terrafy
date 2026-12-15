package tftools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

// MutateTool checks whether a module's tests catch real mistakes. It makes
// mutants of the module (a security setting turned off, a network opened
// to the internet, a variable validation removed), runs the tests on each
// in a scratch copy and reports the mutants no test noticed. A test suite
// that passes on a mutant would also pass on that mistake in a real change.
type MutateTool struct{ E *Engine }

func (MutateTool) Name() string { return "tf_test_mutate" }
func (MutateTool) Description() string {
	return "Check whether a module's terraform tests catch real mistakes: Terrafy makes mutants of the module (a boolean security " +
		"setting flipped, a CIDR opened to 0.0.0.0/0, a variable validation removed, other booleans flipped), runs the tests on each in a " +
		"scratch copy and reports the mutation score and the mutants no test noticed. The module itself never changes. The tests must " +
		"only plan or mock every provider. Use it after the tests pass with tf_test, then add assertions for the survivors that matter."
}
func (MutateTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"dir":{"type":"string","description":"Module directory; default the project root"},
"max":{"type":"integer","description":"Most mutants to try (default 12, at most 30)"}},"additionalProperties":false}`)
}
func (MutateTool) Kind() tools.Kind { return tools.KindExecute }
func (t MutateTool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Dir string `json:"dir"`
	}
	_ = json.Unmarshal(input, &in)
	abs, _ := env.Resolve(in.Dir)
	a := tools.Action{Tool: "tf_test_mutate", Kind: tools.KindExecute, Risk: tools.RiskNormal, Summary: "Mutation test of " + env.Rel(abs), Target: env.Rel(abs), RuleHint: "tf_test_mutate"}
	execRisk(&a, abs, "plan")
	return a, nil
}

// mutant is one deliberate mistake in one file of the module.
type mutant struct {
	File string // file name inside the module directory
	What string
	Src  []byte
	rank int // lower runs first
}

func (t MutateTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Dir string `json:"dir"`
		Max int    `json:"max"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	if t.E.Runner.Bin == nil {
		return tools.Errorf("%v", ErrNoTerraform)
	}
	max := in.Max
	if max <= 0 {
		max = 12
	}
	max = min(max, 30)
	dir, m, err := t.E.ModuleDir(env, in.Dir)
	if err != nil {
		return tools.Errorf("%v", err)
	}
	if applies, reasons := testSafety(dir); applies {
		return tools.Errorf("the tests of %s create real resources (%s); mutation testing would run them once per mutant. Mock every provider (mock_provider) or use command = plan", env.Rel(dir), strings.Join(reasons, "; "))
	}
	if len(testFilesIn(dir)) == 0 {
		return tools.Errorf("%s has no .tftest.hcl files (in the module or its tests directory); write plan runs with mock providers first", env.Rel(dir))
	}
	mutants := mutantsOf(dir, m, max)
	if len(mutants) == 0 {
		return &tools.Result{Content: "Nothing in " + env.Rel(dir) + " to mutate: no boolean settings, CIDRs or variable validations.", Summary: "nothing to mutate"}
	}
	progress := progressFn(env)
	workRoot, err := os.MkdirTemp("", "terrafy-mutate-")
	if err != nil {
		return tools.Errorf("%v", err)
	}
	defer os.RemoveAll(workRoot)
	rel, err := filepath.Rel(t.E.Root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = "."
	}
	src := t.E.Root
	if rel == "." && dir != t.E.Root {
		src = dir
	}
	if err := copyProject(src, workRoot); err != nil {
		return tools.Errorf("copying the module: %v", err)
	}
	work := filepath.Join(workRoot, rel)
	if out, err := t.E.Runner.InitScratch(ctx, work, progress); err != nil || out.ExitCode != 0 {
		return tools.Errorf("terraform init in the scratch copy failed: %s", lastLine(outCombined(out, err)))
	}
	runTests := func() (bool, string) {
		out, err := t.E.Runner.Run(ctx, work, []string{"test", "-no-color"}, terraform.RunOptions{})
		if err != nil {
			return false, err.Error()
		}
		return out.ExitCode == 0, tools.StripANSI(out.Combined())
	}
	if ok, text := runTests(); !ok {
		return tools.Errorf("the tests fail on the unchanged module, so mutants would prove nothing; fix them first:\n%s", tailLines(text, 15))
	}
	var killed, survived []string
	for i, mu := range mutants {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(fmt.Sprintf("mutant %d of %d: %s\n", i+1, len(mutants), mu.What))
		}
		path := filepath.Join(work, mu.File)
		orig, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if err := os.WriteFile(path, mu.Src, 0o644); err != nil {
			continue
		}
		ok, _ := runTests()
		_ = os.WriteFile(path, orig, 0o644)
		if ok {
			survived = append(survived, mu.What)
		} else {
			killed = append(killed, mu.What)
		}
	}
	tried := len(killed) + len(survived)
	var b strings.Builder
	fmt.Fprintf(&b, "Mutation score %d/%d for %s: the tests noticed %d of %d deliberate mistakes.\n", len(killed), tried, env.Rel(dir), len(killed), tried)
	if len(survived) > 0 {
		b.WriteString("Survived (every test still passed):\n")
		for _, s := range survived {
			b.WriteString("  - " + s + "\n")
		}
		b.WriteString("Add assertions for the survivors that matter, for example `assert { condition = <resource>.<attribute> == <value> }` in a plan run, " +
			"or expect_failures for a validation; then run tf_test and tf_test_mutate again. A survivor can also be a setting that does not matter.\n")
	}
	if len(killed) > 0 {
		b.WriteString("Caught:\n")
		for _, k := range killed {
			b.WriteString("  - " + k + "\n")
		}
	}
	return &tools.Result{Content: env.Limit(b.String()), Summary: fmt.Sprintf("mutation score %d/%d", len(killed), tried)}
}

func outCombined(out *terraform.Output, err error) string {
	if err != nil {
		return err.Error()
	}
	if out == nil {
		return ""
	}
	return tools.StripANSI(out.Combined())
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// testFilesIn lists the .tftest.hcl files terraform test runs for dir.
func testFilesIn(dir string) []string {
	var files []string
	for _, d := range []string{dir, filepath.Join(dir, "tests")} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tftest.hcl") {
				files = append(files, filepath.Join(d, e.Name()))
			}
		}
	}
	return files
}

var (
	cidrRE = regexp.MustCompile(`^"(\d{1,3}\.){3}\d{1,3}/\d{1,2}"$`)
	// securityWords mark booleans whose flip is a security or data-loss
	// mistake; they are tried before other booleans.
	securityWords = []string{"encrypt", "public", "protection", "versioning", "block_", "restrict", "ssl", "tls", "https", "secure",
		"logging", "multi_az", "final_snapshot", "auth", "kms", "rotation", "prevent_destroy", "deletion", "backup", "mfa", "private"}
)

func securityName(name string) bool {
	for _, w := range securityWords {
		if strings.Contains(name, w) {
			return true
		}
	}
	return false
}

// mutantsOf builds up to max mutants of the module's .tf files, the most
// telling first: CIDRs opened to the internet, security booleans flipped,
// variable validations removed, then other booleans.
func mutantsOf(dir string, m *terraform.Module, max int) []mutant {
	var out []mutant
	files := append([]string(nil), m.Files...)
	sort.Strings(files)
	for _, name := range files {
		if !strings.HasSuffix(name, ".tf") || terraform.IsOverrideFile(name) {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		out = append(out, fileMutants(name, src)...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].rank < out[j].rank })
	if len(out) > max {
		out = out[:max]
	}
	return out
}

// fileMutants walks one file. Each mutant comes from a fresh parse, edited
// at the path of one attribute or block, so mutants never mix.
func fileMutants(name string, src []byte) []mutant {
	f, diags := hclwrite.ParseConfig(src, name, hcl.InitialPos)
	if diags.HasErrors() {
		return nil
	}
	var out []mutant
	edit := func(path []int, change func(*hclwrite.Body) bool) []byte {
		g, d := hclwrite.ParseConfig(src, name, hcl.InitialPos)
		if d.HasErrors() {
			return nil
		}
		body := g.Body()
		for _, i := range path {
			body = body.Blocks()[i].Body()
		}
		if !change(body) {
			return nil
		}
		return g.Bytes()
	}
	var walk func(body *hclwrite.Body, path []int, label string)
	walk = func(body *hclwrite.Body, path []int, label string) {
		attrs := body.Attributes()
		names := make([]string, 0, len(attrs))
		for n := range attrs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, an := range names {
			expr := strings.TrimSpace(string(attrs[an].Expr().BuildTokens(nil).Bytes()))
			an := an
			switch {
			case expr == "true" || expr == "false":
				flipped := expr != "true"
				p := append([]int(nil), path...)
				if src := edit(p, func(b *hclwrite.Body) bool { b.SetAttributeValue(an, cty.BoolVal(flipped)); return true }); src != nil {
					rank := 3
					if securityName(an) {
						rank = 1
					}
					out = append(out, mutant{File: name, What: fmt.Sprintf("%s: %s = %v (was %s)", label, an, flipped, expr), Src: src, rank: rank})
				}
			case strings.Contains(an, "cidr") && strings.Contains(expr, "/") && !strings.Contains(expr, "0.0.0.0/0"):
				p := append([]int(nil), path...)
				if src := edit(p, func(b *hclwrite.Body) bool { return openCIDRs(b.GetAttribute(an)) }); src != nil {
					out = append(out, mutant{File: name, What: fmt.Sprintf("%s: %s opened to 0.0.0.0/0", label, an), Src: src, rank: 0})
				}
			}
		}
		for i, blk := range body.Blocks() {
			child := append(append([]int(nil), path...), i)
			switch {
			case len(path) == 0 && blk.Type() == "variable" && len(blk.Labels()) == 1:
				for j, inner := range blk.Body().Blocks() {
					if inner.Type() != "validation" {
						continue
					}
					j := j
					if src := edit(child, func(b *hclwrite.Body) bool { return b.RemoveBlock(b.Blocks()[j]) }); src != nil {
						out = append(out, mutant{File: name, What: fmt.Sprintf("variable %s: validation removed", blk.Labels()[0]), Src: src, rank: 2})
					}
				}
			case len(path) == 0 && (blk.Type() == "resource" || blk.Type() == "data") && len(blk.Labels()) == 2:
				label := blk.Labels()[0] + "." + blk.Labels()[1]
				if blk.Type() == "data" {
					label = "data." + label
				}
				walk(blk.Body(), child, label)
			case len(path) > 0 && len(path) < 3 && blk.Type() != "lifecycle" && blk.Type() != "dynamic":
				walk(blk.Body(), child, label+" "+blk.Type())
			}
		}
	}
	walk(f.Body(), nil, "")
	return out
}

// openCIDRs replaces every CIDR string literal of an attribute with
// 0.0.0.0/0 and reports whether there was one.
func openCIDRs(attr *hclwrite.Attribute) bool {
	if attr == nil {
		return false
	}
	changed := false
	tokens := attr.Expr().BuildTokens(nil)
	for i := 0; i+2 < len(tokens); i++ {
		quoted := `"` + string(tokens[i+1].Bytes) + `"`
		if string(tokens[i].Bytes) == `"` && string(tokens[i+2].Bytes) == `"` && cidrRE.MatchString(quoted) {
			tokens[i+1].Bytes = []byte("0.0.0.0/0")
			changed = true
		}
	}
	return changed
}

// copyProject copies a project for a scratch run, without Terraform's
// working directories, git data and state files.
func copyProject(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if d.IsDir() {
			switch d.Name() {
			case ".terraform", ".git", ".terrafy", "node_modules", ".terragrunt-cache":
				if rel != "." {
					return filepath.SkipDir
				}
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if strings.Contains(d.Name(), ".tfstate") || !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		o, err := os.Create(filepath.Join(dst, rel))
		if err != nil {
			return err
		}
		if _, err := io.Copy(o, in); err != nil {
			o.Close()
			return err
		}
		return o.Close()
	})
}
