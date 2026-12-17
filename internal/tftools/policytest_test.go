package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

const costCenterRule = `package terrafy.rules.acme

import data.terrafy.lib
import rego.v1

findings contains f if {
	some r in lib.resources("aws_s3_bucket")
	not lib.unknown(r, "tags")
	tags := lib.val(r, "tags", {})
	not tags.CostCenter
	f := lib.finding("ACME-001", r, "medium", "baseline", "Bucket has no CostCenter tag", "Add tags = { CostCenter = ... }.")
}
`

func TestPolicyTestTool(t *testing.T) {
	root := t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".terrafy/policies/acme.rego", costCenterRule)
	write(".terrafy/policies/fixtures/bad/main.tf", "resource \"aws_s3_bucket\" \"b\" {\n  bucket = \"b\"\n}\n")
	write(".terrafy/policies/fixtures/good/main.tf", "resource \"aws_s3_bucket\" \"b\" {\n  bucket = \"b\"\n  tags   = { CostCenter = \"42\" }\n}\n")
	cfg := config.Defaults()
	e := NewEngine(root, t.TempDir(), cfg, nil)
	env := &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
	run := func(in string) *tools.Result {
		return PolicyTestTool{E: e}.Run(context.Background(), env, json.RawMessage(in))
	}
	res := run(`{"cases":[{"dir":".terrafy/policies/fixtures/bad","expect":["ACME-001"]},{"dir":".terrafy/policies/fixtures/good"}]}`)
	if res.IsError || res.Summary != "2 of 2 case(s) pass" {
		t.Fatalf("%+v", res)
	}
	for _, want := range []string{
		"PASS .terrafy/policies/fixtures/bad\n  ACME-001 aws_s3_bucket.b main.tf:1 Bucket has no CostCenter tag (medium)",
		"PASS .terrafy/policies/fixtures/good",
		"does not run these rules yet: list the directory in [policy] dirs",
	} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
	if strings.Contains(res.Content, "TFY-") {
		t.Errorf("built-in findings reported:\n%s", res.Content)
	}
	// A wrong expectation fails, naming both sides.
	res = run(`{"cases":[{"dir":".terrafy/policies/fixtures/good","expect":["ACME-001"]},{"dir":".terrafy/policies/fixtures/bad"}]}`)
	if res.Summary != "0 of 2 case(s) pass" || !strings.Contains(res.Content, "FAIL .terrafy/policies/fixtures/good: expected but not reported: ACME-001") ||
		!strings.Contains(res.Content, "FAIL .terrafy/policies/fixtures/bad: reported but not expected: ACME-001") {
		t.Errorf("%+v", res)
	}
	// Once listed in [policy] dirs, the gate runs them.
	e.Cfg.Policy.Dirs = []string{".terrafy/policies"}
	if res := run(`{"cases":[{"dir":".terrafy/policies/fixtures/good"}]}`); !strings.Contains(res.Content, "The quality gate runs these rules.") {
		t.Errorf("%s", res.Content)
	}
	// A rule that does not compile says where.
	write(".terrafy/policies/broken.rego", "package terrafy.rules.broken\n\nfindings contains f if {\n\tf := undefined_thing\n}\n")
	res = run(`{"cases":[{"dir":".terrafy/policies/fixtures/good"}]}`)
	if !res.IsError || !strings.Contains(res.Content, "does not compile") || !strings.Contains(res.Content, "broken.rego:4") {
		t.Errorf("%+v", res)
	}
}
