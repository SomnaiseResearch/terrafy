package scan

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terra/internal/project"
)

func TestNoSourceOrSecrets(t *testing.T) {
	for tool, raw := range map[string]string{
		"gitleaks":  `[{"File":"main.tf","StartLine":10,"RuleID":"key","Secret":"sensitive","Match":"sensitive"}]`,
		"trivy":     `{"Results":[{"Target":"main.tf","Misconfigurations":[{"ID":"AWS-001","Title":"public","CauseMetadata":{"StartLine":10,"Code":"sensitive"}}]}]}`,
		"checkov":   `{"summary":{"failed":1},"results":{"failed_checks":[{"check_id":"id","check_name":"public","file_path":"main.tf","file_line_range":[10,11],"code_block":"sensitive"}]}}`,
		"tfsec":     `{"results":[{"rule_id":"id","rule_description":"public","location":{"filename":"main.tf","start_line":10},"description":"sensitive"}]}`,
		"kics":      `{"files_parsed":1,"queries_total":5,"total_counter":1,"queries":[{"query_id":"id","query_name":"public","files":[{"file_name":"main.tf","line":10,"actual_value":"sensitive"}]}]}`,
		"terrascan": `{"results":{"scan_summary":{"violated_policies":1},"violations":[{"rule_id":"id","description":"public","line":10,"file":"main.tf","resource_name":"sensitive"}]}}`,
		"tflint":    `{"issues":[{"rule":{"name":"id"},"message":"public","range":{"filename":"main.tf","start":{"line":10}},"source":"sensitive"}]}`,
	} {
		got, err := parse(tool, []byte(raw))
		data, _ := json.Marshal(got)
		if err != nil || len(got) != 1 || got[0].Line != 10 || strings.Contains(string(data), "sensitive") {
			t.Fatal(tool, got, err)
		}
	}
}
func TestIncompleteReports(t *testing.T) {
	for _, name := range Names {
		if _, err := parse(name, []byte("{}")); err == nil {
			t.Error(name)
		}
	}
}
func TestConftest(t *testing.T) {
	got, err := parse("conftest", []byte(`[{"filename":"main.tf","successes":3,"failures":[{"msg":"access denied","metadata":{"query":"data.main.deny"}}]}]`))
	if err != nil || len(got) != 1 || got[0].Severity != "high" {
		t.Fatal(got, err)
	}
}
func TestMissing(t *testing.T) {
	p, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Root.Close()
	t.Setenv("PATH", t.TempDir())
	reports, err := Run(t.Context(), p, "all")
	if err != nil || len(reports) != len(Names) {
		t.Fatal(err)
	}
	for i, r := range reports {
		if r.Status != "missing" || r.Tool != Names[i] {
			t.Fatal(r)
		}
	}
}
