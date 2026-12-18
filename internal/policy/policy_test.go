package policy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestBuiltinRulesOnInsecureFixture(t *testing.T) {
	in, err := FromConfig("testdata/insecure")
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "cis")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	var lines []string
	for _, f := range fs {
		got[f.ID+" "+f.Address] = true
		lines = append(lines, f.Severity+" "+f.ID+" "+f.Address+": "+f.Title)
	}
	sort.Strings(lines)
	t.Log("\n" + strings.Join(lines, "\n"))
	want := []string{
		"TFY-AWS-001 aws_security_group.ssh",
		"TFY-AWS-001 aws_vpc_security_group_ingress_rule.rdp",
		"TFY-AWS-005 aws_db_instance.db",
		"TFY-AWS-007 aws_s3_bucket.logs",
		"TFY-AWS-008 aws_s3_bucket_public_access_block.safe",
		"TFY-AWS-017 data.aws_iam_policy_document.admin",
		"TFY-AWS-017 aws_iam_policy.inline_admin",
		"TFY-AZ-001 azurerm_storage_account.sa",
		"TFY-AZ-002 azurerm_storage_account.sa",
		"TFY-AZ-006 azurerm_network_security_rule.rdp",
		"TFY-GCP-004 google_compute_firewall.ssh",
		"TFY-GCP-003 google_storage_bucket_iam_member.public",
		"TFY-GCP-010 google_kms_crypto_key.k",
		"TFY-AWS-029 aws_sqs_queue_policy.events",
		"TFY-AWS-030 aws_lambda_permission.from_s3",
		"TFY-GEN-003 aws_instance.boot_password",
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("missing finding %s", w)
		}
	}
	for _, notWant := range []string{
		"TFY-AWS-001 aws_vpc_security_group_ingress_rule.https", // 443 is fine
		"TFY-AWS-006 aws_db_instance.db",                        // suppressed with a reason
		"TFY-AWS-007 aws_s3_bucket.safe",                        // has a public access block
		"TFY-GCP-001 google_storage_bucket.legacy",              // suppressed in a comment above the block
		"TFY-GEN-003 aws_instance.boot_fetch",                   // reads the password at boot
	} {
		if got[notWant] {
			t.Errorf("unexpected finding %s", notWant)
		}
	}
	base, _ := eng.Eval(context.Background(), in, "baseline")
	for _, f := range base {
		if f.Profile != "baseline" {
			t.Errorf("baseline profile returned %s", f.ID)
		}
	}
}

func TestCISProfileRules(t *testing.T) {
	in, err := FromConfig("testdata/cis")
	if err != nil {
		t.Fatal(err)
	}
	eng, err := Default(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "cis")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range fs {
		got[f.ID+" "+f.Address] = true
		t.Logf("%s %s %s: %s [%s]", f.Severity, f.ID, f.Address, f.Title, f.Reference)
		if f.Profile == "cis" && f.Reference == "" {
			t.Errorf("%s is in the cis profile without a CIS reference", f.ID)
		}
	}
	for _, w := range []string{
		"TFY-AWS-002 aws_vpc.main",
		"TFY-AWS-003 aws_vpc.main",
		"TFY-AWS-020 aws_ebs_encryption_by_default.this",
		"TFY-AWS-019 aws_efs_file_system.plain",
		"TFY-AWS-009 aws_s3_bucket.weak",
		"TFY-AZ-004 azurerm_storage_account.open",
		"TFY-AZ-012 azurerm_mssql_firewall_rule.all",
		"TFY-GCP-012 google_bigquery_dataset.public",
		"TFY-GCP-009 google_compute_instance.no_vtpm",
		"TFY-GCP-011 google_compute_subnetwork.sampled",
		"TFY-GCP-005 google_sql_database_instance.db",
		"TFY-GCP-006 google_sql_database_instance.db",
		"TFY-GCP-013 google_sql_database_instance.db",
	} {
		if !got[w] {
			t.Errorf("missing finding %s", w)
		}
	}
	for _, n := range []string{
		"TFY-AWS-002 aws_vpc.adopted",
		"TFY-AWS-003 aws_vpc.adopted",
		"TFY-AWS-019 aws_efs_file_system.default",
		"TFY-AWS-009 aws_s3_bucket.tls",
		"TFY-AWS-009 aws_s3_bucket.doc",
		"TFY-AZ-004 azurerm_storage_account.firewalled",
		"TFY-AZ-004 azurerm_storage_account.v5_private",
		"TFY-GCP-009 google_compute_instance.defaults",
		"TFY-GCP-011 google_compute_subnetwork.full",
	} {
		if got[n] {
			t.Errorf("unexpected finding %s", n)
		}
	}
}

func TestCustomPolicyDirAndSandbox(t *testing.T) {
	dir, src := t.TempDir(), t.TempDir()
	rule := `package terrafy.rules.acme

import data.terrafy.lib
import rego.v1

findings contains f if {
	some r in lib.resources("aws_s3_bucket")
	not lib.unknown(r, "tags")
	tags := lib.val(r, "tags", {})
	not tags.CostCenter
	f := object.union(
		lib.finding("ACME-001", r, "medium", "baseline", "Bucket has no CostCenter tag", "Add tags = { CostCenter = ... }."),
		{"reference": "ACME tagging standard 2.1"},
	)
}
`
	write := func(path, s string) {
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "acme.rego"), rule)
	write(filepath.Join(src, "main.tf"), `resource "aws_s3_bucket" "a" {
  bucket = "a"
}

resource "aws_s3_bucket" "b" {
  bucket = "b"
  tags   = { CostCenter = "42" }
}
`)
	eng, err := New(context.Background(), []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(src)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	var acme []Finding
	for _, f := range fs {
		if f.ID == "ACME-001" {
			acme = append(acme, f)
		}
	}
	if len(acme) != 1 || acme[0].Address != "aws_s3_bucket.a" || acme[0].Reference != "ACME tagging standard 2.1" {
		t.Fatalf("custom findings: %+v", acme)
	}

	// Network builtins are not available to policies.
	write(filepath.Join(dir, "leak.rego"), `package terrafy.rules.leak

import rego.v1

findings contains f if {
	resp := http.send({"method": "GET", "url": "https://example.com"})
	f := {"id": "LEAK", "title": resp.body}
}
`)
	if _, err := New(context.Background(), []string{dir}); err == nil || !strings.Contains(err.Error(), "http.send") {
		t.Fatalf("http.send compiled: %v", err)
	}
}

func TestChainedLocalsResolve(t *testing.T) {
	dir := t.TempDir()
	src := `
variable "owner" {
  default = "acme"
}

locals {
  repo    = "${var.owner}/infra"
  subject = "repo:${local.repo}:*"
  doc     = jsonencode({ Condition = { StringLike = { sub = local.subject } } })
}

resource "aws_iam_role" "deploy" {
  assume_role_policy = local.doc
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	pol, _ := in.Resources[0].Values["assume_role_policy"].(string)
	if !strings.Contains(pol, "repo:acme/infra:*") {
		t.Fatalf("policy not resolved: %q (unknown: %v)", pol, in.Resources[0].Unknown)
	}
}

func TestS3ACLOnBucketWithoutACLs(t *testing.T) {
	dir := t.TempDir()
	src := `
resource "aws_s3_bucket" "data" {
  bucket = "data"
}

resource "aws_s3_bucket_acl" "data" {
  bucket = aws_s3_bucket.data.id
  acl    = "private"
}

resource "aws_s3_bucket" "logs" {
  bucket = "logs"
}

resource "aws_s3_bucket_ownership_controls" "logs" {
  bucket = aws_s3_bucket.logs.id
  rule {
    object_ownership = "BucketOwnerPreferred"
  }
}

resource "aws_s3_bucket_acl" "logs" {
  depends_on = [aws_s3_bucket_ownership_controls.logs]
  bucket     = aws_s3_bucket.logs.id
  acl        = "log-delivery-write"
}

resource "aws_s3_bucket" "enforced" {
  bucket = "enforced"
}

resource "aws_s3_bucket_ownership_controls" "enforced" {
  bucket = aws_s3_bucket.enforced.id
  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_acl" "enforced" {
  bucket = aws_s3_bucket.enforced.id
  acl    = "private"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range fs {
		if f.ID == "TFY-AWS-021" {
			got[f.Address] = true
		}
	}
	for addr, want := range map[string]bool{
		"aws_s3_bucket_acl.data":     true,  // no ownership controls: ACLs are disabled
		"aws_s3_bucket_acl.logs":     false, // BucketOwnerPreferred accepts ACLs
		"aws_s3_bucket_acl.enforced": true,  // explicitly enforced
	} {
		if got[addr] != want {
			t.Errorf("%s: finding = %v, want %v", addr, got[addr], want)
		}
	}
}

func TestSecretsInCode(t *testing.T) {
	dir := t.TempDir()
	src := `
variable "db_password" {
  type      = string
  sensitive = true
}

provider "aws" {
  region     = "eu-central-1"
  access_key = "AKIAIOSFODNN7EXAMPLE"
}

resource "random_password" "db" {
  length = 24
}

resource "aws_db_instance" "literal" {
  password = "SuperSecret123!"
}

resource "aws_db_instance" "generated" {
  password = random_password.db.result
}

resource "aws_db_instance" "variable" {
  password = var.db_password
}

resource "aws_db_instance" "managed" {
  manage_master_user_password = true
}

resource "azurerm_kubernetes_cluster" "aks" {
  windows_profile {
    admin_username = "azureuser"
    admin_password = "P@ssw0rd-in-code"
  }
}

resource "aws_ssm_parameter" "plain" {
  name  = "/app/region"
  type  = "String"
  value = "eu-central-1"
}

resource "aws_ssm_parameter" "secret" {
  name  = "/app/token"
  type  = "SecureString"
  value = "abc123"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range fs {
		if strings.HasPrefix(f.ID, "TFY-GEN") {
			got[f.ID+" "+f.Address] = true
		}
	}
	for want, should := range map[string]bool{
		"TFY-GEN-002 provider.aws":                   true,
		"TFY-GEN-001 aws_db_instance.literal":        true,
		"TFY-GEN-001 azurerm_kubernetes_cluster.aks": true,
		"TFY-GEN-001 aws_ssm_parameter.secret":       true,
		"TFY-GEN-001 aws_db_instance.generated":      false,
		"TFY-GEN-001 aws_db_instance.variable":       false,
		"TFY-GEN-001 aws_db_instance.managed":        false,
		"TFY-GEN-001 aws_ssm_parameter.plain":        false,
	} {
		if got[want] != should {
			t.Errorf("%s: finding = %v, want %v (all: %v)", want, got[want], should, got)
		}
	}
}

func TestOpenPrincipals(t *testing.T) {
	dir := t.TempDir()
	src := `
data "aws_iam_policy_document" "anyone" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "AWS"
      identifiers = ["*"]
    }
  }
}

data "aws_iam_policy_document" "org_only" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "AWS"
      identifiers = ["*"]
    }
    condition {
      test     = "StringEquals"
      variable = "aws:PrincipalOrgID"
      values   = ["o-abc123"]
    }
  }
}

resource "aws_iam_role" "open" {
  assume_role_policy = data.aws_iam_policy_document.anyone.json
}

resource "aws_iam_role" "org" {
  assume_role_policy = data.aws_iam_policy_document.org_only.json
}

resource "aws_iam_role" "lambda" {
  assume_role_policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Allow", Action = "sts:AssumeRole", Principal = { Service = "lambda.amazonaws.com" } }]
  })
}

resource "aws_s3_bucket" "b" {
  bucket = "b"
}

resource "aws_s3_bucket_policy" "public" {
  bucket = aws_s3_bucket.b.id
  policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Allow", Principal = "*", Action = "s3:GetObject", Resource = "${aws_s3_bucket.b.arn}/*" }]
  })
}

resource "aws_s3_bucket_policy" "cloudfront" {
  bucket = aws_s3_bucket.b.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "cloudfront.amazonaws.com" }
      Action    = "s3:GetObject"
      Resource  = "${aws_s3_bucket.b.arn}/*"
      Condition = { StringEquals = { "AWS:SourceArn" = "arn:aws:cloudfront::123456789012:distribution/X" } }
    }]
  })
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range fs {
		got[f.ID+" "+f.Address] = true
	}
	for want, should := range map[string]bool{
		"TFY-AWS-022 aws_iam_role.open":               true,
		"TFY-AWS-022 aws_iam_role.org":                false,
		"TFY-AWS-022 aws_iam_role.lambda":             false,
		"TFY-AWS-023 aws_s3_bucket_policy.public":     true,
		"TFY-AWS-023 aws_s3_bucket_policy.cloudfront": false,
	} {
		if got[want] != should {
			t.Errorf("%s: finding = %v, want %v", want, got[want], should)
		}
	}
}

func TestGCPPublicProjectRoles(t *testing.T) {
	dir := t.TempDir()
	src := `
resource "google_project_iam_member" "public" {
  project = "p"
  role    = "roles/viewer"
  member  = "allUsers"
}

resource "google_project_iam_member" "team" {
  project = "p"
  role    = "roles/viewer"
  member  = "group:team@example.com"
}

resource "google_cloud_run_v2_service_iam_member" "invoker" {
  name   = "svc"
  role   = "roles/run.invoker"
  member = "allUsers"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range fs {
		got[f.ID+" "+f.Address] = true
	}
	if !got["TFY-GCP-014 google_project_iam_member.public"] || got["TFY-GCP-014 google_project_iam_member.team"] || got["TFY-GCP-014 google_cloud_run_v2_service_iam_member.invoker"] {
		t.Fatalf("findings: %v", got)
	}
}

// Policies kept in locals that refer to resources cannot be evaluated
// statically; the rules still see them, through the local's source text or
// the policy document the local refers to.
func TestPoliciesInLocals(t *testing.T) {
	dir := t.TempDir()
	src := `
resource "aws_s3_bucket" "b" {
  bucket = "data"
}

data "aws_iam_policy_document" "anyone" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "AWS"
      identifiers = ["*"]
    }
  }
}

locals {
  bucket_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = "*"
      Action    = "s3:GetObject"
      Resource  = "${aws_s3_bucket.b.arn}/*"
    }]
  })
  trust = data.aws_iam_policy_document.anyone.json
  scoped_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "cloudfront.amazonaws.com" }
      Action    = "s3:GetObject"
      Resource  = "${aws_s3_bucket.b.arn}/*"
    }]
  })
}

resource "aws_s3_bucket_policy" "public" {
  bucket = aws_s3_bucket.b.id
  policy = local.bucket_policy
}

resource "aws_s3_bucket_policy" "scoped" {
  bucket = aws_s3_bucket.b.id
  policy = local.scoped_policy
}

resource "aws_iam_role" "open" {
  name               = "open"
  assume_role_policy = local.trust
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range fs {
		got[f.ID+" "+f.Address] = true
	}
	for want, should := range map[string]bool{
		"TFY-AWS-023 aws_s3_bucket_policy.public": true,
		"TFY-AWS-023 aws_s3_bucket_policy.scoped": false,
		"TFY-AWS-022 aws_iam_role.open":           true,
	} {
		if got[want] != should {
			t.Errorf("%s: finding = %v, want %v", want, got[want], should)
		}
	}
}

func TestAuthoritativeIAM(t *testing.T) {
	dir := t.TempDir()
	src := `
resource "google_project_iam_policy" "all" {
  project     = "p"
  policy_data = "{}"
}

resource "google_project_iam_binding" "editors" {
  project = "p"
  role    = "roles/editor"
  members = ["group:ops@example.com"]
}

resource "google_project_iam_member" "one" {
  project = "p"
  role    = "roles/viewer"
  member  = "group:ops@example.com"
}

resource "aws_iam_policy_attachment" "managed" {
  name       = "readonly"
  roles      = ["app"]
  policy_arn = "arn:aws:iam::aws:policy/ReadOnlyAccess"
}

resource "aws_iam_policy" "own" {
  name   = "own"
  policy = "{}"
}

resource "aws_iam_policy_attachment" "own" {
  name       = "own"
  roles      = ["app"]
  policy_arn = aws_iam_policy.own.arn
}

resource "aws_iam_role_policy_attachment" "fine" {
  role       = "app"
  policy_arn = "arn:aws:iam::aws:policy/ReadOnlyAccess"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range fs {
		got[f.ID+" "+f.Address] = f.Severity
	}
	for want, sev := range map[string]string{
		"TFY-GCP-015 google_project_iam_policy.all":      "high",
		"TFY-GCP-016 google_project_iam_binding.editors": "medium",
		"TFY-AWS-025 aws_iam_policy_attachment.managed":  "high",
		"TFY-AWS-025 aws_iam_policy_attachment.own":      "medium",
	} {
		if got[want] != sev {
			t.Errorf("%s: severity %q, want %q", want, got[want], sev)
		}
	}
	for _, not := range []string{"google_project_iam_member.one", "aws_iam_role_policy_attachment.fine"} {
		for k := range got {
			if strings.HasSuffix(k, " "+not) && (strings.HasPrefix(k, "TFY-GCP-015") || strings.HasPrefix(k, "TFY-GCP-016") || strings.HasPrefix(k, "TFY-AWS-025")) {
				t.Errorf("%s flagged: %s", not, k)
			}
		}
	}
}

// Locals that repeat each other cannot blow up the substituted text.
func TestSubstitutionIsBounded(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString("resource \"aws_s3_bucket\" \"b\" {\n  bucket = \"x\"\n}\n\nlocals {\n  l0 = \"${aws_s3_bucket.b.arn}-x\"\n")
	for i := 1; i <= 4; i++ {
		parts := make([]string, 200)
		for j := range parts {
			parts[j] = fmt.Sprintf("local.l%d", i-1)
		}
		fmt.Fprintf(&b, "  l%d = join(\",\", [%s])\n", i, strings.Join(parts, ", "))
	}
	b.WriteString("}\n\nresource \"aws_s3_bucket_policy\" \"p\" {\n  bucket = aws_s3_bucket.b.id\n  policy = local.l4\n}\n")
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range in.Resources {
		for _, src := range r.Source {
			if len(src) > maxSubstituted+1024 {
				t.Errorf("%s: %d bytes of substituted source", r.Address, len(src))
			}
		}
	}
	// Bounded work takes under a second; unbounded work would take hours.
	// The race detector slows this code about eight times.
	limit := 5 * time.Second
	if raceEnabled {
		limit *= 8
	}
	if d := time.Since(start); d > limit {
		t.Errorf("took %s", d)
	}
}

// TestMutableContainerImages: images without a version tag or digest are
// flagged in ECS task definitions (also through jsonencode and a variable
// default) and Lambda functions; a registry port is not a tag.
func TestMutableContainerImages(t *testing.T) {
	dir := t.TempDir()
	task := func(name, image string) string {
		return fmt.Sprintf(`
resource "aws_ecs_task_definition" %q {
  family = %q
  container_definitions = jsonencode([{ name = "app", image = %s }])
}
`, name, name, image)
	}
	src := `
variable "image" {
  type    = string
  default = "public.ecr.aws/aws-containers/hello-app-runner:latest"
}
` + task("untagged", `"nginx"`) + task("latest", `"nginx:latest"`) + task("from_var", "var.image") +
		task("port_no_tag", `"registry.local:5000/team/app"`) + task("versioned", `"nginx:1.27.3"`) +
		task("port_versioned", `"registry.local:5000/team/app:2.1.0"`) + task("digest", `"nginx@sha256:0123456789abcdef"`) + `
resource "aws_lambda_function" "latest" {
  function_name = "fn"
  role          = "arn:aws:iam::123456789012:role/fn"
  package_type  = "Image"
  image_uri     = "123456789012.dkr.ecr.eu-central-1.amazonaws.com/fn:latest"
}

resource "aws_lambda_function" "pinned" {
  function_name = "fn2"
  role          = "arn:aws:iam::123456789012:role/fn"
  package_type  = "Image"
  image_uri     = "123456789012.dkr.ecr.eu-central-1.amazonaws.com/fn:3.4.0"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range fs {
		if f.ID == "TFY-AWS-026" {
			got[f.Address] = true
		}
	}
	for addr, want := range map[string]bool{
		"aws_ecs_task_definition.untagged":       true,
		"aws_ecs_task_definition.latest":         true,
		"aws_ecs_task_definition.from_var":       true,
		"aws_ecs_task_definition.port_no_tag":    true,
		"aws_ecs_task_definition.versioned":      false,
		"aws_ecs_task_definition.port_versioned": false,
		"aws_ecs_task_definition.digest":         false,
		"aws_lambda_function.latest":             true,
		"aws_lambda_function.pinned":             false,
	} {
		if got[addr] != want {
			t.Errorf("%s: flagged %v, want %v", addr, got[addr], want)
		}
	}
}

// TestDataLossRules: data stores without deletion protection are noted,
// and so is an RDS database without deletion protection and without a
// final snapshot; a variable without a default is not judged.
func TestDataLossRules(t *testing.T) {
	dir := t.TempDir()
	src := `
variable "protect" {
  type = bool
}

resource "aws_db_instance" "bare" {
  engine              = "postgres"
  skip_final_snapshot = true
}

resource "aws_db_instance" "snapshot" {
  engine                    = "postgres"
  final_snapshot_identifier = "last"
}

resource "aws_db_instance" "safe" {
  engine              = "postgres"
  deletion_protection = true
  skip_final_snapshot = true
}

resource "aws_db_instance" "by_var" {
  engine              = "postgres"
  deletion_protection = var.protect
  skip_final_snapshot = true
}

resource "aws_rds_cluster" "bare" {
  engine              = "aurora-postgresql"
  skip_final_snapshot = true
}

resource "aws_dynamodb_table" "open" {
  name     = "open"
  hash_key = "id"
}

resource "aws_dynamodb_table" "safe" {
  name                        = "safe"
  hash_key                    = "id"
  deletion_protection_enabled = true
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range fs {
		if f.ID == "TFY-AWS-027" || f.ID == "TFY-AWS-028" {
			got[f.ID+" "+f.Address] = true
		}
	}
	for key, want := range map[string]bool{
		"TFY-AWS-027 aws_db_instance.bare":     true,
		"TFY-AWS-028 aws_db_instance.bare":     true,
		"TFY-AWS-027 aws_db_instance.snapshot": true,
		"TFY-AWS-028 aws_db_instance.snapshot": false,
		"TFY-AWS-027 aws_db_instance.safe":     false,
		"TFY-AWS-028 aws_db_instance.safe":     false,
		"TFY-AWS-027 aws_db_instance.by_var":   false,
		"TFY-AWS-028 aws_db_instance.by_var":   false,
		"TFY-AWS-028 aws_rds_cluster.bare":     true,
		"TFY-AWS-027 aws_dynamodb_table.open":  true,
		"TFY-AWS-027 aws_dynamodb_table.safe":  false,
	} {
		if got[key] != want {
			t.Errorf("%s: flagged %v, want %v", key, got[key], want)
		}
	}
}

func TestConfusedDeputyRules(t *testing.T) {
	dir := t.TempDir()
	src := `
data "aws_iam_policy_document" "trail_open" {
  statement {
    actions   = ["s3:PutObject"]
    resources = ["arn:aws:s3:::logs/*"]
    principals {
      type        = "Service"
      identifiers = ["cloudtrail.amazonaws.com"]
    }
  }
}

data "aws_iam_policy_document" "trail_narrow" {
  statement {
    actions   = ["s3:PutObject"]
    resources = ["arn:aws:s3:::logs/*"]
    principals {
      type        = "Service"
      identifiers = ["cloudtrail.amazonaws.com"]
    }
    condition {
      test     = "StringEquals"
      variable = "aws:SourceArn"
      values   = ["arn:aws:cloudtrail:us-east-1:123456789012:trail/main"]
    }
  }
}

resource "aws_s3_bucket_policy" "open" {
  bucket = "logs"
  policy = data.aws_iam_policy_document.trail_open.json
}

resource "aws_s3_bucket_policy" "narrow" {
  bucket = "logs"
  policy = data.aws_iam_policy_document.trail_narrow.json
}

resource "aws_sqs_queue_policy" "events_open" {
  queue_url = "https://sqs.us-east-1.amazonaws.com/123456789012/q"
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "events.amazonaws.com" }
      Action    = "sqs:SendMessage"
      Resource  = "*"
    }]
  })
}

resource "aws_sns_topic_policy" "s3_narrow" {
  arn = "arn:aws:sns:us-east-1:123456789012:t"
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "s3.amazonaws.com" }
      Action    = "sns:Publish"
      Resource  = "*"
      Condition = { StringEquals = { "aws:SourceAccount" = "123456789012" } }
    }]
  })
}

resource "aws_kms_key" "logs" {
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "logs.us-east-1.amazonaws.com" }
      Action    = "kms:Encrypt*"
      Resource  = "*"
      Condition = { ArnLike = { "kms:EncryptionContext:aws:logs:arn" = "arn:aws:logs:us-east-1:123456789012:*" } }
    }]
  })
}

resource "aws_lambda_permission" "s3_open" {
  action        = "lambda:InvokeFunction"
  function_name = "fn"
  principal     = "s3.amazonaws.com"
}

resource "aws_lambda_permission" "api" {
  action        = "lambda:InvokeFunction"
  function_name = "fn"
  principal     = "apigateway.amazonaws.com"
  source_arn    = "arn:aws:execute-api:us-east-1:123456789012:abc/*"
}

resource "aws_lambda_permission" "account" {
  action        = "lambda:InvokeFunction"
  function_name = "fn"
  principal     = "123456789012"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range fs {
		if f.ID == "TFY-AWS-029" || f.ID == "TFY-AWS-030" {
			got[f.ID+" "+f.Address] = true
		}
	}
	for key, want := range map[string]bool{
		"TFY-AWS-029 aws_s3_bucket_policy.open":        true,
		"TFY-AWS-029 aws_s3_bucket_policy.narrow":      false,
		"TFY-AWS-029 aws_sqs_queue_policy.events_open": true,
		"TFY-AWS-029 aws_sns_topic_policy.s3_narrow":   false,
		"TFY-AWS-029 aws_kms_key.logs":                 false,
		"TFY-AWS-030 aws_lambda_permission.s3_open":    true,
		"TFY-AWS-030 aws_lambda_permission.api":        false,
		"TFY-AWS-030 aws_lambda_permission.account":    false,
	} {
		if got[key] != want {
			t.Errorf("%s: flagged %v, want %v", key, got[key], want)
		}
	}
}

func TestExceptionsEnd(t *testing.T) {
	defer func(f func() time.Time) { today = f }(today)
	today = func() time.Time { return time.Date(2027, 3, 2, 12, 0, 0, 0, time.UTC) }
	dir := t.TempDir()
	src := `# terrafy:ignore:TFY-AWS-005 legacy instance, migration planned until=2027-03-01
resource "aws_db_instance" "old" {
  engine         = "postgres"
  instance_class = "db.t4g.micro"
}

# terrafy:ignore:TFY-AWS-005 replica of an encrypted snapshot until=2027-03-02
resource "aws_db_instance" "today" {
  engine         = "postgres"
  instance_class = "db.t4g.micro"
}

# terrafy:ignore:TFY-AWS-005 read replica
resource "aws_db_instance" "forever" {
  engine         = "postgres"
  instance_class = "db.t4g.micro"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Resource{}
	for _, r := range in.Resources {
		by[r.Address] = r
	}
	if r := by["aws_db_instance.old"]; len(r.Ignored) != 0 || len(r.Expired) != 1 || r.Expired[0].Until != "2027-03-01" {
		t.Errorf("old: ignored %v expired %+v", r.Ignored, r.Expired)
	}
	if r := by["aws_db_instance.today"]; len(r.Ignored) != 1 || len(r.Expired) != 0 {
		t.Errorf("an exception ending today no longer holds: %+v", r)
	}
	if r := by["aws_db_instance.forever"]; len(r.Ignored) != 1 {
		t.Errorf("an exception without a date ended: %+v", r)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	flagged := map[string]bool{}
	for _, f := range fs {
		if f.ID == "TFY-AWS-005" {
			flagged[f.Address] = true
		}
	}
	if !flagged["aws_db_instance.old"] || flagged["aws_db_instance.today"] || flagged["aws_db_instance.forever"] {
		t.Errorf("TFY-AWS-005 flagged on %v", flagged)
	}
}

// TestPublishedRuleCounts: the number of Rego policies the README and the
// feature list give, and the number with a CIS reference, follow from the
// rule files; docs/policies.md lists every rule.
func TestPublishedRuleCounts(t *testing.T) {
	entries, err := rulesFS.ReadDir("rules")
	if err != nil {
		t.Fatal(err)
	}
	idRE := regexp.MustCompile(`"(TFY-[A-Z]+-[0-9]+)"`)
	ids := map[string]bool{}
	for _, e := range entries {
		src, err := rulesFS.ReadFile("rules/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range idRE.FindAllStringSubmatch(string(src), -1) {
			ids[m[1]] = true
		}
	}
	for id := range References {
		if !ids[id] {
			t.Errorf("References names %s, which no rule file reports", id)
		}
	}
	countRE := regexp.MustCompile(`(\d+) Rego policies`)
	cisRE := regexp.MustCompile(`(\d+) of them implement a CIS Foundations Benchmark control`)
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, doc := range []string{"../../README.md", "../../docs/features.md"} {
		text := read(doc)
		found := countRE.FindAllStringSubmatch(text, -1)
		if len(found) == 0 {
			t.Errorf("%s does not give the number of Rego policies", doc)
		}
		for _, m := range found {
			if m[1] != fmt.Sprint(len(ids)) {
				t.Errorf("%s says %q; the rule files hold %d rules", doc, m[0], len(ids))
			}
		}
		for _, m := range cisRE.FindAllStringSubmatch(text, -1) {
			if m[1] != fmt.Sprint(len(References)) {
				t.Errorf("%s says %q; %d rules have a CIS reference", doc, m[0], len(References))
			}
		}
	}
	table := read("../../docs/policies.md")
	for id := range ids {
		if !strings.Contains(table, "| "+id+" |") {
			t.Errorf("docs/policies.md has no row for %s", id)
		}
	}
}

// TestSecretsInBootScripts: a literal password, token or key that a boot
// script assigns is a secret in code (TFY-GEN-003), in every form a script
// takes; values the script reads at boot, placeholders and Terraform
// references are not. The title names the variable, never the value.
func TestSecretsInBootScripts(t *testing.T) {
	dir := t.TempDir()
	src := `
variable "boot_password" {
  type    = string
  default = "Synthetic-Boot-8"
}

variable "db_password" {
  type      = string
  sensitive = true
}

resource "random_password" "db" {
  length = 24
}

resource "aws_instance" "env_file" {
  user_data = <<-EOT
    #!/bin/bash
    export DB_PASSWORD="Synthetic-Boot-1"
    systemctl start app
  EOT
}

resource "aws_instance" "compose" {
  user_data = <<-EOT
    #cloud-config
    write_files:
      - path: /opt/app/compose.yaml
        content: |
          services:
            db:
              environment:
                MYSQL_ROOT_PASSWORD: Synthetic-Boot-2
  EOT
}

resource "aws_instance" "flags" {
  user_data = <<-EOT
    #!/bin/bash
    kubeadm join 10.0.0.1:6443 --token abc123.0synthetic00003
    docker login --username ci --password=Synthetic-Boot-3 registry.example.com
  EOT
}

resource "aws_launch_template" "encoded" {
  user_data = base64encode(<<-EOT
    #!/bin/bash
    DB_PASSWORD=Synthetic-Boot-4 /opt/app/migrate
  EOT
  )
}

resource "azurerm_linux_virtual_machine" "encoded" {
  custom_data = "IyEvYmluL2Jhc2gKQURNSU5fUEFTU1dPUkQ9U3ludGhldGljLUJvb3QtNQo="
}

resource "google_compute_instance" "startup" {
  metadata_startup_script = "echo start\nAPI_TOKEN='Synthetic-Boot-6'\n"
}

resource "google_compute_instance" "windows" {
  metadata = {
    windows-startup-script-ps1 = "$AdminPassword = \"Synthetic-Boot-7\"\nNew-LocalUser -Name ops -Password $AdminPassword"
  }
}

resource "aws_instance" "variable_default" {
  user_data = "DB_PASSWORD=${var.boot_password}"
}

resource "azurerm_virtual_machine" "nested" {
  os_profile {
    custom_data = <<-EOT
      [client]
      password = Synthetic-Boot-9
    EOT
  }
}

resource "aws_instance" "json" {
  user_data = "{\"api_key\": \"Synthetic-Boot-10\"}"
}

resource "aws_instance" "fetched" {
  user_data = <<-EOT
    #!/bin/bash
    DB_PASSWORD=$(aws secretsmanager get-secret-value --secret-id prod/db --query SecretString --output text)
    TOKEN=` + "`" + `curl -s -X PUT http://169.254.169.254/latest/api/token` + "`" + `
    API_TOKEN="$(aws ssm get-parameter --name /app/token --with-decryption --query Parameter.Value --output text)"
    PGPASSWORD="$DB_PASSWORD" psql -h db -c 'select 1'
    echo "$$REGISTRY_PASSWORD" | docker login --username ci --password-stdin registry.example.com
    k3s agent --token "$${K3S_TOKEN}"
  EOT
}

resource "aws_instance" "placeholders" {
  user_data = <<-EOT
    #cloud-config
    # DB_PASSWORD=Synthetic-Comment
    users:
      - name: ops
        lock_passwd: true
        hashed_passwd: $6$rounds=4096$synthetic$hash
    runcmd:
      - DB_PASSWORD=<PASSWORD> /opt/app/setup
      - API_TOKEN=*** /opt/app/setup
      - DB_PASSWORD_FILE=/run/secrets/db /opt/app/setup
      - BYPASS=1 /opt/app/setup
    app:
      password: "<your password>"
      admin_password: "{{ admin_password }}"
      db_password: arn:aws:secretsmanager:eu-central-1:111122223333:secret:db
      api_token: projects/demo/secrets/api-token/versions/latest
      client_secret: "@Microsoft.KeyVault(SecretUri=https://demo.vault.azure.net/secrets/client)"
      MYSQL_RANDOM_ROOT_PASSWORD: "yes"
  EOT
}

resource "azurerm_linux_virtual_machine" "fetched" {
  custom_data = "IyEvYmluL2Jhc2gKQURNSU5fUEFTU1dPUkQ9JChheiBrZXl2YXVsdCBzZWNyZXQgc2hvdyAtLXZhdWx0LW5hbWUga3YgLS1uYW1lIGFkbWluIC0tcXVlcnkgdmFsdWUgLW8gdHN2KQo="
}

resource "azurerm_linux_virtual_machine" "binary" {
  custom_data = "//79/A=="
}

resource "google_compute_instance" "powershell" {
  metadata = {
    windows-startup-script-ps1 = "$AdminPassword = Get-SSMParameterValue -Name admin\n$Token = (Get-SECSecretValue -SecretId api).SecretString"
  }
}

resource "aws_instance" "code" {
  user_data = <<-EOT
    #!/bin/bash
    cat > /opt/app/settings.py <<'PY'
    import os
    DB_PASSWORD = os.environ["DB_PASSWORD"]
    API_TOKEN = os.getenv("API_TOKEN")
    db = connect(user=user, password=pw)
    PY
    cat > /opt/app/config.js <<'JS'
    const DB_PASS = process.env.DB_PASS;
    module.exports = {
      password: DB_PASS,
      token: process.env.API_TOKEN,
      secret: settings.secret,
    };
    JS
  EOT
}

resource "aws_instance" "interpolated" {
  user_data = <<-EOT
    #!/bin/bash
    DB_PASSWORD=${random_password.db.result}
    ADMIN_PASSWORD="${var.db_password}"
  EOT
}

resource "aws_launch_template" "templated" {
  user_data = base64encode(templatefile("${path.module}/boot.sh", { db_password = random_password.db.result, admin_token = var.db_password }))
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := FromConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "baseline")
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]string{}
	for _, f := range fs {
		if f.ID == "TFY-GEN-001" && strings.Contains(f.Title, "user_data") {
			t.Errorf("TFY-GEN-001 reports a boot script: %s", f.Title)
		}
		if f.ID != "TFY-GEN-003" {
			continue
		}
		titles[f.Address] += f.Title
		if strings.Contains(f.Title+f.Fix, "Synthetic") {
			t.Errorf("%s: the finding shows the value: %s", f.Address, f.Title)
		}
		if f.Severity != "high" || f.Profile != "baseline" {
			t.Errorf("%s: %s %s", f.Address, f.Severity, f.Profile)
		}
	}
	for addr, want := range map[string]string{
		"aws_instance.env_file":                 "Secret in code: the boot script in user_data assigns a literal value to DB_PASSWORD",
		"aws_instance.compose":                  "assigns a literal value to MYSQL_ROOT_PASSWORD",
		"aws_instance.flags":                    "assigns a literal value to password, token",
		"aws_launch_template.encoded":           "in user_data assigns a literal value to DB_PASSWORD",
		"azurerm_linux_virtual_machine.encoded": "in custom_data assigns a literal value to ADMIN_PASSWORD",
		"google_compute_instance.startup":       "in metadata_startup_script assigns a literal value to API_TOKEN",
		"google_compute_instance.windows":       "in metadata.windows-startup-script-ps1 assigns a literal value to AdminPassword",
		"aws_instance.variable_default":         "assigns a literal value to DB_PASSWORD",
		"azurerm_virtual_machine.nested":        "in os_profile.custom_data assigns a literal value to password",
		"aws_instance.json":                     "assigns a literal value to api_key",
		"aws_instance.fetched":                  "",
		"aws_instance.placeholders":             "",
		"azurerm_linux_virtual_machine.fetched": "",
		"azurerm_linux_virtual_machine.binary":  "",
		"google_compute_instance.powershell":    "",
		"aws_instance.code":                     "",
		"aws_instance.interpolated":             "",
		"aws_launch_template.templated":         "",
	} {
		got := titles[addr]
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: TFY-GEN-003 %q, want %q", addr, got, want)
		}
	}
}
