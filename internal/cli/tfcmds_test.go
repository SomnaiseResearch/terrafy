package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// runCmd runs a command with args in a Terrafy home of its own and returns
// what it wrote to its output and its error.
func runCmd(t *testing.T, cmd *cobra.Command, args ...string) (string, error) {
	t.Helper()
	t.Setenv(brand.EnvVar("HOME"), t.TempDir())
	return execCmd(cmd, args...)
}

// execCmd runs a command with args and returns what it wrote to its output
// and its error.
func execCmd(cmd *cobra.Command, args ...string) (string, error) {
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

// TestBadPathsAreNamed: a missing path, or a file where a module directory
// belongs, is reported as such, not as terraform failing to start, an
// empty workspace or a configuration file below a file.
func TestBadPathsAreNamed(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "main.tf")
	if err := os.WriteFile(file, []byte("resource \"aws_s3_bucket\" \"b\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "nonexistent")
	cases := []struct {
		cmd  func() *cobra.Command
		args []string
		want string
	}{
		{newPlanCmd, []string{missing}, "no such directory: " + missing},
		{newMapCmd, []string{missing}, "no such directory: " + missing},
		{newScanCmd, []string{missing}, "no such directory: " + missing},
		{newCheckCmd, []string{missing}, "no such directory: " + missing},
		{newMapCmd, []string{file}, "not a directory: " + file},
		{newPlanCmd, []string{file}, "not a directory: " + file},
		{newCheckCmd, []string{file}, "not a directory: " + file},
	}
	for _, c := range cases {
		cmd := c.cmd()
		_, err := runCmd(t, cmd, c.args...)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s %s: got %v, want %q", cmd.Name(), strings.Join(c.args, " "), err, c.want)
		}
	}
}

// TestCheckNeedsTerraformFiles: a directory without Terraform files has
// nothing to pass, so check fails with an error (exit 1) instead of
// reporting a passed quality gate.
func TestCheckNeedsTerraformFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := runCmd(t, newCheckCmd(), dir)
	var ee exitError
	if err == nil || errors.As(err, &ee) || err.Error() != "no Terraform files in "+dir {
		t.Fatalf("check of a directory without Terraform files: got %v", err)
	}
}

// TestScanNeedsAScanner: an unknown --tools name, and a scan in which no
// scanner could run, are errors (exit 1) instead of "no findings".
func TestScanNeedsAScanner(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("output \"x\" {\n  value = 1\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := runCmd(t, newScanCmd(), dir, "--tools", "bogus")
	if err == nil || err.Error() != `unknown scanner "bogus" in --tools: use policy, trivy, checkov, tflint, kics, tfsec or terrascan` {
		t.Errorf("unknown scanner: got %v", err)
	}
	// The scanner selection compares names without case, and so does the check.
	if _, err := runCmd(t, newScanCmd(), dir, "--tools", "Policy"); err != nil {
		t.Errorf("--tools Policy: %v", err)
	}
	// With nothing on PATH, trivy is not installed and nothing runs.
	t.Setenv("PATH", t.TempDir())
	_, err = runCmd(t, newScanCmd(), dir, "--tools", "trivy")
	if err == nil || err.Error() != "no scanner could run (not installed: trivy)" {
		t.Errorf("no scanner ran: got %v", err)
	}
}

// TestInvalidFlagValues: a value a flag does not take fails with the
// values it does take, instead of being ignored.
func TestInvalidFlagValues(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("output \"x\" {\n  value = 1\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Without terraform on PATH a lookup that got past the check fails for
	// another reason instead of downloading a provider.
	t.Setenv("PATH", t.TempDir())
	cases := []struct {
		cmd  func() *cobra.Command
		args []string
		want string
	}{
		{newScanCmd, []string{dir, "--tools", "policy", "--format", "xml"}, `invalid --format "xml": use text, json or sarif`},
		{newScanCmd, []string{dir, "--tools", "policy", "--min-severity", "severe"}, `invalid --min-severity "severe": use critical, high, medium, low or info`},
		{newScanCmd, []string{dir, "--tools", "policy", "--fail-on", "HIGH"}, `invalid --fail-on "HIGH": use critical, high, medium, low or info`},
		{newGraphCmd, []string{dir, "--format", "dot"}, `invalid --format "dot": use tree or mermaid`},
		{newPolicyCmd, []string{dir, "--profile", "strict"}, `invalid --profile "strict": use baseline or cis`},
		{newPolicyCmd, []string{dir, "--profile", "off"}, `invalid --profile "off": use baseline or cis`},
		{newSchemaCmd, []string{"aws_s3_bucket", "--dir", dir, "--kind", "resources"}, `invalid --kind "resources": use resource, data, ephemeral or provider`},
		{newDocsCmd, []string{"aws_s3_bucket", "--section", "argument"}, `invalid --section "argument": use all, example, arguments, attributes or import`},
	}
	for _, c := range cases {
		cmd := c.cmd()
		_, err := runCmd(t, cmd, c.args...)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s %s: got %v, want %q", cmd.Name(), strings.Join(c.args, " "), err, c.want)
		}
	}
	// The defaults and the values the help lists still work.
	for _, args := range [][]string{{dir, "--tools", "policy", "--format", "json", "--min-severity", "info", "--fail-on", "critical"}, {dir, "--format", "mermaid"}} {
		cmd := newScanCmd()
		if args[1] == "--format" {
			cmd = newGraphCmd()
		}
		if _, err := runCmd(t, cmd, args...); err != nil {
			t.Errorf("%s %s: %v", cmd.Name(), strings.Join(args, " "), err)
		}
	}
}

// TestSandboxRefusesUnknownOperation: an unknown operation is an error
// that names the valid ones, not the status table.
func TestSandboxRefusesUnknownOperation(t *testing.T) {
	_, err := runCmd(t, newSandboxCmd(), "restart")
	if err == nil || err.Error() != `unknown operation "restart": use status, up or down` {
		t.Fatalf("got %v", err)
	}
}

// TestCheckPrintsNoAgentGuidance: a person who runs check gets the report
// without the instructions written for the agent.
func TestCheckPrintsNoAgentGuidance(t *testing.T) {
	quietGate(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("output \"name\" {\n  value = \"x\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := execCmd(newCheckCmd(), dir)
	if err != nil || !strings.Contains(out, "note: structure: main.tf:1: output \"name\" has no description") || strings.Contains(out, "Priorities:") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestSchemaCommandSpeaksToPeople: terrafy schema prints the schema
// without the note that tells the agent not to fetch it again.
func TestSchemaCommandSpeaksToPeople(t *testing.T) {
	if _, err := terraform.Detect(context.Background(), ""); err != nil {
		t.Skip("terraform not installed")
	}
	out, err := runCmd(t, newSchemaCmd(), "terraform_data", "--dir", t.TempDir())
	if err != nil || !strings.Contains(out, "triggers_replace") || !strings.Contains(out, "(Schema of terraform.io/builtin/terraform ") || strings.Contains(out, "fetch it again") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestPolicyCountsOneResource: the policy header says "1 resource".
func TestPolicyCountsOneResource(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("resource \"terraform_data\" \"x\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, newPolicyCmd(), dir)
	if err != nil || !strings.Contains(out, "profile cis  ·  1 resource\n") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestMCPHintNamesTheConfigFile: the hint for adding an MCP server names
// the configuration file Terrafy reads, also when TERRAFY_HOME moves it.
func TestMCPHintNamesTheConfigFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv(brand.EnvVar("HOME"), home)
	t.Chdir(t.TempDir())
	out, err := execCmd(newMCPCmd())
	if err != nil || !strings.Contains(out, "Add one to "+filepath.Join(home, "config.toml")+", for example") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestPlanJSONKeysAreLowercase: the top level of plan --json uses the same
// key style as the changes in it.
func TestPlanJSONKeysAreLowercase(t *testing.T) {
	plan := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(plan, []byte(driftPlan), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, newPlanCmd(), "--from", plan, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, key := range []string{"create", "update", "replace", "delete", "read", "import", "move", "changes", "drift", "deferred", "move_hints", "output_changes", "complete"} {
		if _, ok := got[key]; !ok {
			t.Errorf("no key %q in %s", key, out)
		}
	}
	if len(got) != 13 {
		t.Errorf("keys %v, want the 13 above", got)
	}
}

// TestHelpNamesExitCodes: the commands CI runs say in --help what their
// exit codes mean.
func TestHelpNamesExitCodes(t *testing.T) {
	for _, c := range []struct {
		cmd  func() *cobra.Command
		want []string
	}{
		{newScanCmd, []string{"Exit code 0: the scan ran and no finding reached --fail-on. Without --fail-on, findings never fail the", "2: a finding has at least the --fail-on severity. 1: an error"}},
		{newCheckCmd, []string{"Exit code 0: the gate passed; notes and suggestions do not fail it. 2: something must be fixed", "1: an error, such as a directory without Terraform files."}},
		{newReviewCmd, []string{"Exit code 0: nothing blocks.", "--fail-on-destroy makes those destroys block too. 2: something blocks", "1: an error, such as an unknown --base"}},
	} {
		cmd := c.cmd()
		out, _ := runCmd(t, cmd, "--help")
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s --help lacks %q:\n%s", cmd.Name(), w, out)
			}
		}
	}
}

// TestPolicyFailOn: policy --fail-on exits with 2 like scan --fail-on when
// a finding reaches the severity.
func TestPolicyFailOn(t *testing.T) {
	dir := t.TempDir()
	db := "resource \"aws_db_instance\" \"db\" {\n  identifier          = \"db\"\n  storage_encrypted   = true\n  publicly_accessible = true\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	var ee exitError
	if _, err := runCmd(t, newPolicyCmd(), dir, "--profile", "baseline", "--fail-on", "high"); !errors.As(err, &ee) || ee.code != 2 {
		t.Errorf("--fail-on high with a high finding: got %v, want exit 2", err)
	}
	if _, err := runCmd(t, newPolicyCmd(), dir, "--profile", "baseline", "--fail-on", "critical", "--json"); err != nil {
		t.Errorf("--fail-on critical without critical findings: %v", err)
	}
	if _, err := runCmd(t, newPolicyCmd(), dir, "--fail-on", "urgent"); err == nil || err.Error() != `invalid --fail-on "urgent": use critical, high, medium, low or info` {
		t.Errorf("--fail-on urgent: %v", err)
	}
}
