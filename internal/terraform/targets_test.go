package terraform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// graphFixture is terraform graph output (Terraform 1.13) for a root with
// a module call, depends_on and a data source.
const graphFixture = `digraph G {
  rankdir = "RL";
  node [shape = rect, fontname = "sans-serif"];
  "data.terraform_remote_state.x" [label="data.terraform_remote_state.x"];
  "terraform_data.a" [label="terraform_data.a"];
  "terraform_data.b" [label="terraform_data.b"];
  "terraform_data.c" [label="terraform_data.c"];
  "terraform_data.d" [label="terraform_data.d"];
  "terraform_data.e" [label="terraform_data.e"];
  "terraform_data.f" [label="terraform_data.f"];
  subgraph "cluster_module.m" {
    label = "module.m"
    fontname = "sans-serif"
    "module.m.terraform_data.free" [label="terraform_data.free"];
    "module.m.terraform_data.inner" [label="terraform_data.inner"];
  }
  "terraform_data.b" -> "terraform_data.a";
  "terraform_data.d" -> "module.m.terraform_data.inner";
  "terraform_data.e" -> "terraform_data.a";
  "terraform_data.f" -> "data.terraform_remote_state.x";
  "module.m.terraform_data.inner" -> "terraform_data.c";
}
`

func TestParseGraph(t *testing.T) {
	nodes, edges := parseGraph(graphFixture)
	if len(nodes) != 9 || nodes[0] != "data.terraform_remote_state.x" || nodes[8] != "module.m.terraform_data.inner" {
		t.Fatalf("nodes: %v", nodes)
	}
	if !reflect.DeepEqual(edges["terraform_data.d"], []string{"module.m.terraform_data.inner"}) || len(edges) != 5 {
		t.Fatalf("edges: %v", edges)
	}
}

func TestMatchAddress(t *testing.T) {
	for _, c := range []struct {
		pattern, addr string
		want          bool
	}{
		{"aws_instance.web", "aws_instance.web", true},
		{"aws_instance.*", "aws_instance.web", true},
		{"aws_instance.*", "module.app.aws_instance.web", false},
		{"module.app", "module.app.aws_instance.web", true},
		{"module.app", "module.app.module.db.aws_db_instance.this", true},
		{"module.app", "module.application.aws_instance.web", false},
		{"module.app.*", "module.app.aws_instance.web", true},
		{"module.*.aws_s3_bucket.logs", "module.a.aws_s3_bucket.logs", true},
		{"module.*.aws_s3_bucket.logs", "module.a.aws_s3_bucket.data", false},
		{"aws_s3_bucket.log?", "aws_s3_bucket.logs", true},
		{"aws_instance.web[0]", "aws_instance.web", true},
		{"aws_instance.web", "aws_instance.web.extra", false},
	} {
		if got := MatchAddress(c.pattern, c.addr); got != c.want {
			t.Errorf("MatchAddress(%q, %q) = %v", c.pattern, c.addr, got)
		}
	}
}

// TestExpandTargets: an exclusion leaves out what depends on it, also
// through modules and depends_on; globs expand; objects only the state has
// stay planned (they are destroyed) unless excluded.
func TestExpandTargets(t *testing.T) {
	nodes, edges := parseGraph(graphFixture)
	stateOnly := []string{`terraform_data.old["x"]`}

	res, err := expandTargets(nodes, edges, stateOnly, nil, []string{"terraform_data.a"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Excluded, []string{"terraform_data.a"}) || !reflect.DeepEqual(res.Dependents, []string{"terraform_data.b", "terraform_data.e"}) {
		t.Errorf("excluded %v, dependents %v", res.Excluded, res.Dependents)
	}
	want := []string{"module.m.terraform_data.free", "module.m.terraform_data.inner", "terraform_data.c", "terraform_data.d", "terraform_data.f", `terraform_data.old["x"]`}
	if !reflect.DeepEqual(res.Targets, want) || res.Total != 9 {
		t.Errorf("targets %v (total %d)", res.Targets, res.Total)
	}

	// Excluding c: the module's inner resource uses it, and d uses that.
	res, err = expandTargets(nodes, edges, nil, nil, []string{"terraform_data.c"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Dependents, []string{"module.m.terraform_data.inner", "terraform_data.d"}) {
		t.Errorf("dependents through the module: %v", res.Dependents)
	}

	// A whole module and a glob target.
	res, err = expandTargets(nodes, edges, nil, []string{"terraform_data.*"}, []string{"module.m"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(res.Targets, " "), "module.m") || contains(res.Targets, "terraform_data.d") || !contains(res.Targets, "terraform_data.a") {
		t.Errorf("targets %v", res.Targets)
	}
	if !strings.Contains(res.Summary(), "Excluded: module.m.terraform_data.free, module.m.terraform_data.inner.") ||
		!strings.Contains(res.Summary(), "depend on an excluded resource: terraform_data.d.") {
		t.Errorf("summary: %s", res.Summary())
	}

	for _, c := range []struct{ targets, excludes []string }{
		{nil, []string{"aws_instance.nope"}},
		{nil, []string{`terraform_data.a["x"]`}},
		{[]string{"aws_*.x"}, nil},
		{[]string{"terraform_data.a"}, []string{"terraform_data.*", "module.m"}},
	} {
		if _, err := expandTargets(nodes, edges, nil, c.targets, c.excludes); err == nil {
			t.Errorf("targets %v, excludes %v: no error", c.targets, c.excludes)
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestNeedsTargeting(t *testing.T) {
	if NeedsTargeting([]string{"aws_instance.web", `aws_s3_bucket.b["*"]`}, nil) {
		t.Error("plain targets and a star inside an instance key need no expansion")
	}
	if !NeedsTargeting([]string{"module.app.*"}, nil) || !NeedsTargeting(nil, []string{"module.app"}) {
		t.Error("globs and exclusions need expansion")
	}
}

// TestExpandTargetsLive runs terraform graph and a targeted plan on
// terraform_data, which needs no provider download.
func TestExpandTargetsLive(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not installed")
	}
	bin, err := Detect(context.Background(), "terraform")
	if err != nil {
		t.Skip("terraform not found")
	}
	dir := t.TempDir()
	files := map[string]string{
		"main.tf": "resource \"terraform_data\" \"a\" {\n  input = \"a\"\n}\nresource \"terraform_data\" \"b\" {\n  input = terraform_data.a.output\n}\n" +
			"resource \"terraform_data\" \"c\" {\n  input = \"c\"\n}\nmodule \"m\" {\n  source = \"./m\"\n}\n",
		"m/main.tf": "resource \"terraform_data\" \"inner\" {\n  input = \"inner\"\n}\n",
	}
	for n, body := range files {
		p := filepath.Join(dir, n)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := &Runner{Bin: bin}
	if out, err := r.Run(context.Background(), dir, []string{"init", "-input=false", "-no-color"}, RunOptions{}); err != nil || out.ExitCode != 0 {
		t.Fatalf("init: %v %v", err, out)
	}
	tg, err := r.ExpandTargets(context.Background(), dir, nil, []string{"terraform_data.a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tg.Targets, []string{"module.m.terraform_data.inner", "terraform_data.c"}) || !reflect.DeepEqual(tg.Dependents, []string{"terraform_data.b"}) {
		t.Fatalf("targeting %+v", tg)
	}
	res, err := r.Plan(context.Background(), dir, t.TempDir(), PlanOptions{Targets: tg.Targets})
	if err != nil {
		t.Fatal(err)
	}
	if res.Analysis.Create != 2 {
		t.Errorf("the targeted plan creates c and the module's resource only: %+v", res.Analysis)
	}
}
