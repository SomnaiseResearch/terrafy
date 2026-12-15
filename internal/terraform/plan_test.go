package terraform

import "testing"

func TestStatefulTypesAreExact(t *testing.T) {
	for typ, want := range map[string]bool{
		"aws_s3_bucket": true, "aws_s3_bucket_policy": false, "aws_kms_key_policy": false, "aws_s3_object": true,
		"aws_elasticache_replication_group": true, "google_sql_database_instance": true, "google_storage_bucket_iam_member": false,
	} {
		if isStateful(typ) != want {
			t.Errorf("%s: stateful = %v, want %v", typ, !want, want)
		}
	}
}

// TestEgressIsNotExposure: a new security group that allows outbound
// traffic anywhere (the AWS default) opens nothing to the internet.
func TestEgressIsNotExposure(t *testing.T) {
	egress := map[string]any{"egress": []any{map[string]any{"cidr_blocks": []any{"0.0.0.0/0"}}}, "ingress": []any{map[string]any{"cidr_blocks": []any{"10.0.0.0/8"}}}}
	if openInbound("aws_security_group", egress) {
		t.Error("egress to anywhere counted as inbound exposure")
	}
	ssh := map[string]any{"ingress": []any{map[string]any{"cidr_blocks": []any{"0.0.0.0/0"}, "from_port": 22.0}}}
	if !openInbound("aws_security_group", ssh) {
		t.Error("ingress from anywhere not seen")
	}
	if openInbound("google_compute_firewall", map[string]any{"direction": "EGRESS", "source_ranges": []any{"0.0.0.0/0"}}) {
		t.Error("an egress firewall counted as exposure")
	}
}
