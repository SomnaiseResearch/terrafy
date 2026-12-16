package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/SomnaiseResearch/terrafy/internal/audit"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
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
	out, err := runDrift(t, "--from", plan, "--who=false")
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
	if out, err := runDrift(t, "--from", clean, "--who=false"); err != nil || !strings.Contains(out, "No object changed outside Terraform") {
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

// TestDriftChangedBy: each drifted object is looked up by what its cloud's
// audit log knows it by (ID, name, ARN with its region) and gets the last
// change outside Terraform; a log that cannot be read is said once per
// cloud and not asked again.
func TestDriftChangedBy(t *testing.T) {
	plan := `{
  "format_version": "1.2",
  "resource_drift": [
    {"address": "aws_security_group.web", "mode": "managed", "type": "aws_security_group", "name": "web",
     "change": {"actions": ["update"], "before": {"id": "sg-0123", "arn": "arn:aws:ec2:eu-central-1:123456789012:security-group/sg-0123", "ingress": []}, "after": {"ingress": [{"from_port": 22}]}}},
    {"address": "aws_s3_bucket.logs", "mode": "managed", "type": "aws_s3_bucket", "name": "logs",
     "change": {"actions": ["update"], "before": {"id": "acme-logs", "bucket": "acme-logs", "tags": {}}, "after": {"tags": {"x": "y"}}}},
    {"address": "google_compute_firewall.ssh", "mode": "managed", "type": "google_compute_firewall", "name": "ssh",
     "change": {"actions": ["update"], "before": {"id": "projects/acme/global/firewalls/ssh", "project": "acme"}, "after": {}}},
    {"address": "google_storage_bucket.b", "mode": "managed", "type": "google_storage_bucket", "name": "b",
     "change": {"actions": ["update"], "before": {"id": "b", "project": "acme"}, "after": {}}}
  ]
}`
	var p tfjson.Plan
	if err := json.Unmarshal([]byte(plan), &p); err != nil {
		t.Fatal(err)
	}
	r := driftResult{Module: "prod", Drift: terraform.Analyze(&p).Drift, plan: &p}
	var queries []audit.Query
	changes := func(_ context.Context, _ audit.Run, q audit.Query) ([]audit.Event, error) {
		queries = append(queries, q)
		switch {
		case q.Cloud == "gcp":
			return nil, errors.New("PERMISSION_DENIED: logging.logEntries.list")
		case q.Names[0] == "sg-0123":
			return []audit.Event{
				{Time: time.Date(2026, 12, 15, 14, 2, 0, 0, time.UTC), Who: "arn:aws:sts::123456789012:assumed-role/Admin/alice", Action: "AuthorizeSecurityGroupIngress", Via: "console"},
				{Time: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), Who: "ci", Action: "CreateSecurityGroup", Via: "Terraform"},
			}, nil
		}
		return nil, nil
	}
	got := changedBy(context.Background(), r, changes, nil)
	if want := "arn:aws:sts::123456789012:assumed-role/Admin/alice via console, AuthorizeSecurityGroupIngress on 2026-12-15 14:02 UTC"; got["aws_security_group.web"] != want {
		t.Errorf("security group: %q", got["aws_security_group.web"])
	}
	if got["aws_s3_bucket.logs"] != "no change in the audit log's history" {
		t.Errorf("bucket: %q", got["aws_s3_bucket.logs"])
	}
	if !strings.HasPrefix(got["google_compute_firewall.ssh"], "audit log not readable: PERMISSION_DENIED") || got["google_storage_bucket.b"] != got["google_compute_firewall.ssh"] {
		t.Errorf("gcp: %q / %q", got["google_compute_firewall.ssh"], got["google_storage_bucket.b"])
	}
	if len(queries) != 3 || queries[0].Region != "eu-central-1" || strings.Join(queries[1].Names, ",") != "acme-logs" || queries[2].Project != "acme" {
		t.Errorf("queries %+v", queries)
	}
	r.ChangedBy = got
	report, _ := driftReport([]driftResult{r})
	if !strings.Contains(report, "| Changed by |") || !strings.Contains(report, "assumed-role/Admin/alice via console") {
		t.Errorf("report:\n%s", report)
	}
}
