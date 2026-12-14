package policy

import (
	"context"
	"sort"
	"strings"
	"testing"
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
