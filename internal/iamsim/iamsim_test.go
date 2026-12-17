package iamsim

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSimulateFromConfig(t *testing.T) {
	m, err := Load("testdata/app", "testdata")
	if err != nil {
		t.Fatal(err)
	}
	if m.Region != "eu-central-1" || m.Account != "{{account}}" {
		t.Errorf("region %q account %q", m.Region, m.Account)
	}
	for _, c := range []struct {
		principal, action, ref, verdict, by string
	}{
		{"aws_iam_role.worker", "sqs:ReceiveMessage", "aws_sqs_queue.orders", "allowed", "aws_iam_role_policy.worker, statement 1"},
		{"aws_iam_role.worker", "sqs:ReceiveMessage", "aws_sqs_queue.other", "denied", ""},
		{"aws_iam_role.worker", "s3:GetObject", "aws_s3_bucket.data", "allowed", "aws_iam_role_policy.worker, statement 2"},
		{"aws_iam_role.worker", "s3:DeleteObject", "aws_s3_bucket.data", "explicit-deny", `aws_s3_bucket_policy.data, statement "DenyDeletes"`},
		{"aws_iam_role.worker", "kms:Decrypt", "aws_kms_key.data", "denied", ""},
		{"aws_iam_role.worker", "kms:Decrypt", "aws_kms_key.open", "allowed", "aws_iam_role_policy.worker, statement 3"},
		{"aws_iam_role.worker", "dynamodb:GetItem", "*", "denied", ""},
		{"aws_iam_role.worker", "logs:PutLogEvents", "*", "allowed", "AWS managed policy service-role/AWSLambdaBasicExecutionRole, statement 1"},
		// A managed policy not known offline may allow it.
		{"aws_iam_role.reader", "sqs:ReceiveMessage", "aws_sqs_queue.orders", "unknown", ""},
		{"aws_iam_role.reader", "sqs:ReceiveMessage", "aws_sqs_queue.other", "allowed", "aws_iam_role.reader inline policy read, statement 1"},
		{"aws_iam_role.reader", "s3:ListBucket", "aws_s3_bucket.data", "conditional", "aws_iam_role.reader inline policy read, statement 3"},
		// Through the group.
		{"aws_iam_user.ci", "iam:CreateRole", "*", "allowed", "AWS managed policy AdministratorAccess, statement 1"},
	} {
		d, err := m.Simulate(c.principal, c.action, c.ref)
		if err != nil {
			t.Fatal(err)
		}
		if d.Verdict != c.verdict || c.by != "" && strings.Join(d.By, "|") != c.by {
			t.Errorf("%s %s on %s: %s by %v, want %s by %s (notes %v)", c.principal, c.action, c.ref, d.Verdict, d.By, c.verdict, c.by, d.Notes)
		}
	}
	d, _ := m.Simulate("aws_iam_role.worker", "kms:Decrypt", "aws_kms_key.data")
	if !strings.Contains(strings.Join(d.Notes, " "), "key policy neither allows the principal") {
		t.Errorf("kms notes: %v", d.Notes)
	}
	d, _ = m.Simulate("aws_iam_role.worker", "dynamodb:GetItem", "*")
	if !strings.Contains(strings.Join(d.Notes, " "), "permissions boundary does not") {
		t.Errorf("boundary notes: %v", d.Notes)
	}
	d, _ = m.Simulate("aws_iam_role.reader", "s3:ListBucket", "aws_s3_bucket.data")
	if strings.Join(d.Conditions, ",") != "StringLike s3:prefix" {
		t.Errorf("conditions: %v", d.Conditions)
	}
	if Trusts(m.Principals["aws_iam_role.worker"], "lambda.amazonaws.com") != "allowed" || Trusts(m.Principals["aws_iam_role.reader"], "lambda.amazonaws.com") != "denied" {
		t.Error("trust")
	}
	if got := m.Name(m.Objects["aws_sqs_queue.orders"].ARN); got != "aws_sqs_queue.orders" {
		t.Errorf("name: %s", got)
	}
}

func TestHolesMakeAnswersUnknown(t *testing.T) {
	m, err := Load("testdata/app", "testdata")
	if err != nil {
		t.Fatal(err)
	}
	// The reader may read objects of a bucket named by a variable without
	// a value: maybe this one.
	d, err := m.Simulate("aws_iam_role.reader", "s3:GetObject", "aws_s3_bucket.data")
	if err != nil {
		t.Fatal(err)
	}
	if d.Verdict != "unknown" {
		t.Errorf("verdict %s, notes %v", d.Verdict, d.Notes)
	}
	for _, c := range []struct {
		pattern, arn string
		want         outcome
	}{
		{"arn:aws:sqs:*:*:orders", "arn:aws:sqs:{{region}}:{{account}}:orders", oYes},
		{"arn:aws:sqs:eu-west-1:111122223333:orders", "arn:aws:sqs:{{region}}:{{account}}:orders", oMaybe},
		{"arn:aws:sqs:eu-west-1:111122223333:other", "arn:aws:sqs:{{region}}:{{account}}:orders", oNo},
		{"arn:aws:sqs:eu-west-1:1111:orders", "arn:aws:sqs:{{region}}:{{account}}:orders", oNo},
		{"arn:aws:s3:::data/uploads/*", "arn:aws:s3:::data/{{object key}}", oMaybe},
		{"arn:aws:s3:::data/*", "arn:aws:s3:::data/{{object key}}", oYes},
	} {
		if got := matchARN(c.pattern, c.arn); got != c.want {
			t.Errorf("matchARN(%s, %s) = %v, want %v", c.pattern, c.arn, got, c.want)
		}
	}
}

func TestGlobsIntersect(t *testing.T) {
	for _, c := range []struct {
		p, q string
		want bool
	}{
		{"a*", "*b", true},
		{"*x*", "*y*", true},
		{"abc", "abd", false},
		{"a?c", "a*", true},
		{"arn:aws:iam::*:root", "arn:aws:iam::*:role/admin", false},
	} {
		if got := globsIntersect(c.p, c.q); got != c.want {
			t.Errorf("globsIntersect(%q, %q) = %v", c.p, c.q, got)
		}
	}
}

// TestLocalsFollowNamesAsTheyBecomeKnown: a local that reads an ARN is
// first evaluated before the name behind it is known; it must follow
// once the name is, or a policy linked through it is lost.
func TestLocalsFollowNamesAsTheyBecomeKnown(t *testing.T) {
	dir := t.TempDir()
	src := `locals {
  topic_arn = aws_sns_topic.topic.arn
}

resource "aws_sns_topic" "topic" {
  name = "events"
}

resource "aws_sns_topic_policy" "topic" {
  arn = local.topic_arn
  policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Allow", Principal = { Service = "s3.amazonaws.com" }, Action = "SNS:Publish", Resource = "arn:aws:sns:*:*:events" }]
  })
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	topic := m.Objects["aws_sns_topic.topic"]
	if len(topic.Policies) != 1 {
		t.Fatalf("topic policies: %+v", topic.Policies)
	}
	if got := ServiceMay("s3.amazonaws.com", "sns:Publish", topic.Target()); got != "allowed" {
		t.Errorf("S3 may publish: %s", got)
	}
}
