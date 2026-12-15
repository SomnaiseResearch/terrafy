package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const driftPlan = `{
  "format_version": "1.2",
  "terraform_version": "1.13.1",
  "resource_drift": [
    {"address": "aws_db_instance.main", "mode": "managed", "type": "aws_db_instance", "name": "main",
     "provider_name": "registry.terraform.io/hashicorp/aws",
     "change": {"actions": ["delete"], "before": {"identifier": "main"}, "after": null}},
    {"address": "aws_security_group.web", "mode": "managed", "type": "aws_security_group", "name": "web",
     "provider_name": "registry.terraform.io/hashicorp/aws",
     "change": {"actions": ["update"], "before": {"ingress": []}, "after": {"ingress": [{"from_port": 22, "to_port": 22, "cidr_blocks": ["0.0.0.0/0"]}]}}}
  ]
}`

func runDrift(t *testing.T, args ...string) (string, error) {
	cmd := newDriftCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

// TestDriftReport: each object changed outside Terraform is reported with
// its risk, and drift exits with 2 so CI notices.
func TestDriftReport(t *testing.T) {
	dir := t.TempDir()
	plan := filepath.Join(dir, "plan.json")
	if err := os.WriteFile(plan, []byte(driftPlan), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runDrift(t, "--from", plan)
	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("exit %v", err)
	}
	for _, want := range []string{"2 objects changed outside Terraform in 1 module", "`aws_db_instance.main` | delete | critical", "`aws_security_group.web` | update (ingress", "| high |", "@terrafy adopt this drift"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	clean := filepath.Join(dir, "clean.json")
	if err := os.WriteFile(clean, []byte(`{"format_version": "1.2"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runDrift(t, "--from", clean); err != nil || !strings.Contains(out, "No object changed outside Terraform") {
		t.Fatalf("no drift: %v\n%s", err, out)
	}
}

// TestDriftIssue: one open issue labelled drift is opened, then updated,
// and closed when the drift is gone.
func TestDriftIssue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for gh")
	}
	bin := t.TempDir()
	calls, state := filepath.Join(bin, "calls.log"), filepath.Join(bin, "open.txt")
	script := "#!/bin/sh\necho \"$@\" >> " + calls + "\ncase \"$1 $2\" in\n" +
		"\"issue list\") cat " + state + " 2>/dev/null || true ;;\n" +
		"\"issue create\") cat > /dev/null; echo https://github.com/o/r/issues/7 ;;\n" +
		"\"issue edit\") cat > /dev/null ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if err := driftIssue(ctx, "report", 2); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte("7"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := driftIssue(ctx, "report", 1); err != nil {
		t.Fatal(err)
	}
	if err := driftIssue(ctx, "report", 0); err != nil {
		t.Fatal(err)
	}
	log, _ := os.ReadFile(calls)
	for _, want := range []string{"issue create --title Drift: 2 objects changed outside Terraform --label drift --body-file -",
		"issue edit 7 --title Drift: 1 object changed outside Terraform --body-file -", "issue comment 7", "issue close 7"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("missing %q in\n%s", want, log)
		}
	}
}
