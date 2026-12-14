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
