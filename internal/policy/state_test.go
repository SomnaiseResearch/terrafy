package policy

import (
	"context"
	"testing"
)

func TestFromStateRebuildsReferences(t *testing.T) {
	in := FromState([]StateObject{
		{Address: "aws_s3_bucket.logs", Type: "aws_s3_bucket", Name: "logs", Values: map[string]any{"id": "shop-logs", "bucket": "shop-logs", "arn": "arn:aws:s3:::shop-logs"}},
		{Address: "aws_s3_bucket_public_access_block.logs", Type: "aws_s3_bucket_public_access_block", Name: "logs", Values: map[string]any{
			"id": "shop-logs", "bucket": "shop-logs", "block_public_acls": true, "block_public_policy": true, "ignore_public_acls": true, "restrict_public_buckets": true}},
		{Address: "aws_s3_bucket.open", Type: "aws_s3_bucket", Name: "open", Values: map[string]any{"id": "shop-open", "bucket": "shop-open"}},
		{Address: "aws_vpc.main", Type: "aws_vpc", Name: "main", Values: map[string]any{"id": "vpc-1"}},
		{Address: "aws_flow_log.main", Type: "aws_flow_log", Name: "main", Values: map[string]any{"id": "fl-1", "vpc_id": "vpc-1"}},
	})
	refs := map[string]map[string][]string{}
	for _, r := range in.Resources {
		refs[r.Address] = r.Refs
	}
	if got := refs["aws_s3_bucket_public_access_block.logs"]["bucket"]; len(got) != 1 || got[0] != "aws_s3_bucket.logs" {
		t.Errorf("the public access block points at %v", got)
	}
	if got := refs["aws_flow_log.main"]["vpc_id"]; len(got) != 1 || got[0] != "aws_vpc.main" {
		t.Errorf("the flow log points at %v", got)
	}
	if len(refs["aws_s3_bucket.logs"]) != 0 {
		t.Errorf("the bucket points at %v", refs["aws_s3_bucket.logs"])
	}

	eng, err := Default(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "cis")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, f := range fs {
		found[f.ID+" "+f.Address] = true
	}
	if !found["TFY-AWS-007 aws_s3_bucket.open"] {
		t.Errorf("the bucket without a public access block is not reported: %v", found)
	}
	if found["TFY-AWS-007 aws_s3_bucket.logs"] {
		t.Errorf("the bucket with a public access block is reported")
	}
	if found["TFY-AWS-003 aws_vpc.main"] {
		t.Errorf("the VPC with a flow log is reported")
	}
}

// A state holds generated secrets as values too: the literal check is for
// code.
func TestFromStateLeavesSecretLiteralsToTheCode(t *testing.T) {
	in := FromState([]StateObject{{Address: "aws_db_instance.main", Type: "aws_db_instance", Name: "main",
		Values: map[string]any{"id": "db", "password": "generated-by-random-password", "storage_encrypted": true}}})
	eng, err := Default(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fs, err := eng.Eval(context.Background(), in, "cis")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if f.ID == "TFY-GEN-001" {
			t.Errorf("a deployed password is reported as a literal: %+v", f)
		}
	}
}
