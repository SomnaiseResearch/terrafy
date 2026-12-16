package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/terraform"
)

// TestExplainGroupsAPlanByCause: on a real repository and a plan in JSON,
// explain names what caused each change and puts the unexplained first;
// unexplained changes exit 2.
func TestExplainGroupsAPlanByCause(t *testing.T) {
	r := newReviewRepo(t)
	r.write("envs/prod/variables.tf", "variable \"size\" {\n  type    = string\n  default = \"t3.micro\"\n}\n")
	r.write("envs/prod/main.tf", "resource \"aws_instance\" \"app\" {\n  count         = 1\n  instance_type = var.size\n}\n\nresource \"aws_s3_bucket\" \"logs\" {\n  bucket = \"logs\"\n}\n\nresource \"aws_iam_role\" \"ci\" {\n  name = \"ci\"\n}\n")
	r.commit("base")
	r.git("checkout", "-q", "-b", "change")
	r.write("envs/prod/variables.tf", "variable \"size\" {\n  type    = string\n  default = \"t3.small\"\n}\n")
	r.write("envs/prod/main.tf", "resource \"aws_instance\" \"app\" {\n  count         = 1\n  instance_type = var.size\n}\n\nresource \"aws_s3_bucket\" \"logs\" {\n  bucket = \"logs-v2\"\n}\n\nresource \"aws_iam_role\" \"ci\" {\n  name = \"ci\"\n}\n")
	r.commit("change")
	plan := `{"format_version":"1.2","terraform_version":"1.13.1","resource_changes":[
 {"address":"aws_instance.app[0]","mode":"managed","type":"aws_instance","name":"app","index":0,"provider_name":"registry.terraform.io/hashicorp/aws","change":{"actions":["update"],"before":{"instance_type":"t3.micro"},"after":{"instance_type":"t3.small"}}},
 {"address":"aws_s3_bucket.logs","mode":"managed","type":"aws_s3_bucket","name":"logs","provider_name":"registry.terraform.io/hashicorp/aws","change":{"actions":["delete","create"],"before":{"bucket":"logs"},"after":{"bucket":"logs-v2"},"replace_paths":[["bucket"]]}},
 {"address":"aws_iam_role.ci","mode":"managed","type":"aws_iam_role","name":"ci","provider_name":"registry.terraform.io/hashicorp/aws","change":{"actions":["update"],"before":{"max_session_duration":3600},"after":{"max_session_duration":7200}}}]}`
	planFile := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(planFile, []byte(plan), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(r.dir, "envs", "prod"))
	out, err := execCmd(newExplainCmd(), planFile, "--base", "main")
	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("exit: %v\n%s", err, out)
	}
	unexplained := strings.Index(out, "**Not explained by this change: 1**")
	byVar := strings.Index(out, "**`var.size` changed: 1**")
	byBlock := strings.Index(out, "**`aws_s3_bucket.logs` changed (main.tf:6): 1**")
	if unexplained < 0 || byVar < 0 || byBlock < 0 || unexplained > byVar || unexplained > byBlock {
		t.Fatalf("causes:\n%s", out)
	}
	for _, want := range []string{"- update `aws_iam_role.ci`", "- update `aws_instance.app[0]`", "- replace `aws_s3_bucket.logs` (replaced because of bucket)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

// TestChangedLines reads git diff -U0 hunks: added and changed lines, a
// pure deletion around its position, and files of child module folders.
func TestChangedLines(t *testing.T) {
	diff := "diff --git a/envs/prod/main.tf b/envs/prod/main.tf\n--- a/envs/prod/main.tf\n+++ b/envs/prod/main.tf\n@@ -3 +3 @@\n-a\n+b\n@@ -10,2 +9,0 @@\n-x\n-y\n" +
		"diff --git a/envs/prod/modules/net/main.tf b/envs/prod/modules/net/main.tf\n--- a/envs/prod/modules/net/main.tf\n+++ b/envs/prod/modules/net/main.tf\n@@ -1 +1,2 @@\n-a\n+b\n+c\n"
	changed, dirs := changedLines(diff, "envs/prod")
	if !changed["main.tf"][3] || !changed["main.tf"][9] || !changed["main.tf"][10] || len(changed["main.tf"]) != 3 {
		t.Fatalf("main.tf lines %v", changed["main.tf"])
	}
	if !dirs[filepath.Join("modules", "net")] || changed[filepath.Join("modules", "net", "main.tf")] != nil {
		t.Fatalf("dirs %v, changed %v", dirs, changed)
	}
}

// TestExplainVirtual explains a branch without a plan file: the virtual
// plan's change is attributed to the variable default the branch changed.
func TestExplainVirtual(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not installed")
	}
	if bin, err := terraform.Detect(context.Background(), "terraform"); err != nil || !atLeast111(bin.Version) {
		t.Skip("needs terraform 1.11 or later")
	}
	r := newReviewRepo(t)
	r.write("stack/variables.tf", "variable \"size\" {\n  type    = string\n  default = \"small\"\n}\n")
	r.write("stack/main.tf", "resource \"terraform_data\" \"app\" {\n  input = var.size\n}\n\nresource \"terraform_data\" \"other\" {\n  input = \"fixed\"\n}\n")
	r.commit("base")
	r.write("stack/variables.tf", "variable \"size\" {\n  type    = string\n  default = \"large\"\n}\n")
	out, err := runCmd(t, newRoot(), "explain", "--virtual", filepath.Join(r.dir, "stack"), "--base", "HEAD")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "## What causes the plan's 1 change") || !strings.Contains(out, "var.size") || !strings.Contains(out, "update `terraform_data.app`") || strings.Contains(out, "terraform_data.other") {
		t.Fatalf("output:\n%s", out)
	}
}
