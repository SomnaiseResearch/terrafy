package iamsim

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIntegrations(t *testing.T) {
	m, err := Load("testdata/integrations", "testdata")
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, r := range m.Requirements() {
		if r.Blocking {
			t.Errorf("a delivery blocks: %s", r.Text)
		}
		texts = append(texts, r.Text)
	}
	got := strings.Join(texts, "\n")
	for _, want := range []string{
		`aws_s3_bucket_notification.uploads: s3.amazonaws.com may not lambda:InvokeFunction on aws_lambda_function.resize, so the apply fails: S3 checks the destination when the notification is configured and refuses the whole configuration; add an aws_lambda_permission for aws_lambda_function.resize with principal = "s3.amazonaws.com" and source_arn = aws_s3_bucket.uploads.arn.`,
		"aws_s3_bucket_notification.uploads does not depend on aws_lambda_permission.audit_s3, which lets S3 deliver to aws_lambda_function.audit: S3 checks that when the notification is configured, and Terraform may create both at the same time, so the apply fails now and then; add depends_on = [aws_lambda_permission.audit_s3].",
		"aws_s3_bucket_notification.uploads does not depend on aws_sqs_queue_policy.events, which lets S3 deliver to aws_sqs_queue.events",
		"aws_s3_bucket_notification.uploads: aws_sqs_queue.events is encrypted with aws_kms_key.events, whose key policy does not let s3.amazonaws.com kms:GenerateDataKey and kms:Decrypt",
		"aws_sns_topic_subscription.orders: sns.amazonaws.com may not sqs:SendMessage on aws_sqs_queue.orders, so messages published to the topic never reach it; allow sns.amazonaws.com sqs:SendMessage in the queue policy of aws_sqs_queue.orders, on condition that aws:SourceArn is aws_sns_topic.orders.arn.",
		`aws_cloudwatch_event_target.nightly: events.amazonaws.com may not lambda:InvokeFunction on aws_lambda_function.resize, so the rule's events never reach it; add an aws_lambda_permission for aws_lambda_function.resize with principal = "events.amazonaws.com" and source_arn = aws_cloudwatch_event_rule.nightly.arn.`,
		"aws_apigatewayv2_integration.resize: apigateway.amazonaws.com may not lambda:InvokeFunction on aws_lambda_function.resize, so requests through the API fail",
		`aws_cloudwatch_log_subscription_filter.app: logs.amazonaws.com may not lambda:InvokeFunction on aws_lambda_function.audit, so the log events never reach it; add an aws_lambda_permission for aws_lambda_function.audit with principal = "logs.amazonaws.com" and source_arn = aws_cloudwatch_log_group.app.arn.`,
		"aws_lb_target_group_attachment.resize: elasticloadbalancing.amazonaws.com may not lambda:InvokeFunction on aws_lambda_function.resize, so requests to the target group fail",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, not := range []string{
		"on aws_lambda_function.audit, so the bucket's events", // a permission lets S3 in
		"sqs:SendMessage on aws_sqs_queue.events",              // the queue policy lets S3 in
		"aws_api_gateway_integration.audit",                    // a permission lets API Gateway in
		"aws_s3_bucket_notification.archive",                   // granted, and ordered by depends_on
	} {
		if strings.Contains(got, not) {
			t.Errorf("%q reported:\n%s", not, got)
		}
	}
}

func TestServiceMay(t *testing.T) {
	fn := Target{ARN: "arn:aws:lambda:eu-central-1:111122223333:function:f", Policies: []Statement{
		{Effect: "Allow", Actions: []string{"lambda:InvokeFunction"}, Principals: []string{"Service:s3.amazonaws.com"}, Resources: []string{"arn:aws:lambda:eu-central-1:111122223333:function:f"}, Conditions: []string{"ArnLike AWS:SourceArn"}},
	}}
	for _, c := range []struct{ service, want string }{
		{"s3.amazonaws.com", "conditional"},
		{"events.amazonaws.com", "denied"},
	} {
		if got := ServiceMay(c.service, "lambda:InvokeFunction", fn); got != c.want {
			t.Errorf("%s: %s, want %s", c.service, got, c.want)
		}
	}
	// A key with the default policy lets no service in.
	if got := ServiceMay("s3.amazonaws.com", "kms:Decrypt", Target{ARN: "arn:aws:kms:eu-central-1:111122223333:key/k", KMS: true}); got != "denied" {
		t.Errorf("default key policy: %s", got)
	}
	fn.PolicyUnknown = true
	if got := ServiceMay("events.amazonaws.com", "lambda:InvokeFunction", fn); got != "unknown" {
		t.Errorf("unknown policy: %s", got)
	}
}

// TestSourceArnConditions: a Lambda permission for one bucket does not let
// another bucket's notifications in.
func TestSourceArnConditions(t *testing.T) {
	dir := t.TempDir()
	src := `resource "aws_s3_bucket" "a" {
  bucket = "a"
}

resource "aws_s3_bucket" "b" {
  bucket = "b"
}

resource "aws_lambda_function" "fn" {
  function_name = "fn"
}

resource "aws_lambda_permission" "a" {
  function_name = aws_lambda_function.fn.function_name
  action        = "lambda:InvokeFunction"
  principal     = "s3.amazonaws.com"
  source_arn    = aws_s3_bucket.a.arn
}

resource "aws_s3_bucket_notification" "b" {
  bucket = aws_s3_bucket.b.id
  lambda_function {
    lambda_function_arn = aws_lambda_function.fn.arn
    events              = ["s3:ObjectCreated:*"]
  }
  depends_on = [aws_lambda_permission.a]
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, r := range m.integrations() {
		texts = append(texts, r.Text)
	}
	got := strings.Join(texts, "\n")
	if !strings.Contains(got, "aws_s3_bucket_notification.b: s3.amazonaws.com may not lambda:InvokeFunction on aws_lambda_function.fn, so the apply fails") {
		t.Errorf("a permission for bucket a let bucket b in:\n%s", got)
	}
}
