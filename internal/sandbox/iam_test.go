package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeAuth knows a few operations the way the AWS service reference does.
func fakeAuth(_ context.Context, prefix, op string) ([]string, bool, error) {
	known := map[string][]string{
		"s3/CreateBucket":          {"s3:CreateBucket"},
		"s3/HeadBucket":            {"s3:ListBucket"},
		"s3/GetBucketCors":         {"s3:GetBucketCORS", "s3express:GetBucketCORS"},
		"s3/DeleteBucket":          {"s3:DeleteBucket"},
		"s3/ListTagsForResource":   {"s3:ListTagsForResource"},
		"sqs/CreateQueue":          {"sqs:CreateQueue"},
		"sqs/GetQueueAttributes":   {"sqs:GetQueueAttributes"},
		"sqs/DeleteQueue":          {"sqs:DeleteQueue"},
		"logs/CreateLogGroup":      {"logs:CreateLogGroup"},
		"logs/DescribeLogGroups":   {"logs:DescribeLogGroups"},
		"elasticloadbalancing/Foo": {"elasticloadbalancing:Foo"},
	}
	a, ok := known[prefix+"/"+op]
	return a, ok, nil
}

func TestRolesFrom(t *testing.T) {
	calls := []APICall{
		{Service: "STS", Operation: "GetCallerIdentity", Phase: "plan"},
		{Service: "IAM", Operation: "GetUser", Phase: "plan"},
		{Service: "S3", Operation: "CreateBucket", Phase: "apply", ResourceType: "aws_s3_bucket"},
		{Service: "S3", Operation: "HeadBucket", Phase: "apply", ResourceType: "aws_s3_bucket"},
		{Service: "S3", Operation: "HeadBucket", Phase: "plan", ResourceType: "aws_s3_bucket"},
		{Service: "S3", Operation: "GetBucketCors", Phase: "plan", ResourceType: "aws_s3_bucket"},
		{Service: "S3 Control", Operation: "ListTagsForResource", Phase: "plan", ResourceType: "aws_s3_bucket"},
		{Service: "S3", Operation: "DeleteBucket", Phase: "destroy", ResourceType: "aws_s3_bucket"},
		{Service: "SQS", Operation: "CreateQueue", Phase: "apply", ResourceType: "aws_sqs_queue"},
		{Service: "SQS", Operation: "GetQueueAttributes", Phase: "plan", ResourceType: "aws_sqs_queue"},
		{Service: "SQS", Operation: "DeleteQueue", Phase: "destroy", ResourceType: "aws_sqs_queue"},
		{Service: "CloudWatch Logs", Operation: "CreateLogGroup", Phase: "apply", ResourceType: "aws_cloudwatch_log_group"},
		{Service: "SQS", Operation: "SomethingNew", Phase: "apply", ResourceType: "aws_sqs_queue"},
	}
	r, err := RolesFrom(context.Background(), calls, fakeAuth)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"s3:GetBucketCORS", "s3:ListBucket", "s3:ListTagsForResource", "sqs:GetQueueAttributes"}; !reflect.DeepEqual(r.Plan, want) {
		t.Errorf("plan %v", r.Plan)
	}
	if want := []string{"logs:CreateLogGroup", "s3:CreateBucket", "s3:GetBucketCORS", "s3:ListBucket", "s3:ListTagsForResource", "sqs:CreateQueue", "sqs:GetQueueAttributes"}; !reflect.DeepEqual(r.Apply, want) {
		t.Errorf("apply %v", r.Apply)
	}
	if want := []string{"s3:DeleteBucket", "s3:GetBucketCORS", "s3:ListBucket", "s3:ListTagsForResource", "sqs:DeleteQueue", "sqs:GetQueueAttributes"}; !reflect.DeepEqual(r.Destroy, want) {
		t.Errorf("destroy %v", r.Destroy)
	}
	if !reflect.DeepEqual(r.Unmapped, []string{"SQS/SomethingNew"}) || r.Calls != 10 {
		t.Errorf("unmapped %v, calls %d", r.Unmapped, r.Calls)
	}
	failing := func(context.Context, string, string) ([]string, bool, error) {
		return nil, false, errors.New("offline")
	}
	if _, err := RolesFrom(context.Background(), calls, failing); err == nil || !strings.Contains(err.Error(), "service reference") {
		t.Errorf("err %v", err)
	}
}

func TestPolicyJSON(t *testing.T) {
	doc := PolicyJSON("TerrafyApply", []string{"cognito-idp:CreateUserPool", "s3:CreateBucket", "s3:ListBucket"})
	var parsed struct {
		Version   string
		Statement []struct {
			Sid      string
			Effect   string
			Action   []string
			Resource string
		}
	}
	if err := json.Unmarshal([]byte(doc), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Version != "2012-10-17" || len(parsed.Statement) != 2 || parsed.Statement[0].Sid != "TerrafyApplyCognitoIdp" ||
		parsed.Statement[1].Sid != "TerrafyApplyS3" || len(parsed.Statement[1].Action) != 2 || parsed.Statement[1].Resource != "*" {
		t.Errorf("%s", doc)
	}
}

func TestIAMPrefix(t *testing.T) {
	for svc, want := range map[string]string{"S3": "s3", "S3 Control": "s3", "CloudWatch Logs": "logs", "Elastic Load Balancing v2": "elasticloadbalancing",
		"EC2": "ec2", "DynamoDB": "dynamodb", "Secrets Manager": "secretsmanager", "SFN": "states", "EventBridge": "events"} {
		if got := iamPrefix(svc); got != want {
			t.Errorf("iamPrefix(%q) = %q, want %q", svc, got, want)
		}
	}
}

// TestReadCalls reads a provider debug log in the format of
// terraform-provider-aws 6.x: records over several lines, rpc.method
// naming the service and operation, tf_rpc telling reads from changes.
func TestReadCalls(t *testing.T) {
	log := `2026-12-16T12:49:45.465+0100 [DEBUG] provider.terraform-provider-aws_v6.75.0_x5: HTTP Request Sent: http.user_agent="APN/1.0 HashiCorp/1.0 Terraform/1.13.1" rpc.method=IAM/GetUser tf_aws.sdk=aws-sdk-go-v2 tf_rpc=ConfigureProvider http.request.body="Action=GetUser
&Version=2010-05-08
" aws.region=us-east-1 timestamp="2026-12-16T12:49:45.465+0100"
2026-12-16T12:49:45.900+0100 [DEBUG] provider.terraform-provider-aws_v6.75.0_x5: HTTP Response Received: rpc.method=S3/CreateBucket tf_rpc=ApplyResourceChange
2026-12-16T12:49:46.001+0100 [DEBUG] provider.terraform-provider-aws_v6.75.0_x5: HTTP Request Sent: tf_resource_type=aws_s3_bucket rpc.method=S3/CreateBucket tf_req_id=1 tf_rpc=ApplyResourceChange aws.s3.bucket=logs
2026-12-16T12:49:47.001+0100 [DEBUG] provider.terraform-provider-aws_v6.75.0_x5: HTTP Request Sent: rpc.method="S3 Control/ListTagsForResource" tf_rpc=ReadResource tf_resource_type=aws_s3_bucket
2026-12-16T12:49:48.001+0100 [DEBUG] provider.terraform-provider-aws_v5.80.0_x5: HTTP Request Sent: aws.service=SQS aws.operation=CreateQueue tf_rpc=ApplyResourceChange tf_resource_type=aws_sqs_queue
`
	path := filepath.Join(t.TempDir(), "apply.log")
	if err := os.WriteFile(path, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range readCalls(path, "apply") {
		got = append(got, c.Phase+" "+c.Service+"/"+c.Operation+" "+c.ResourceType)
	}
	want := []string{"plan IAM/GetUser ", "apply S3/CreateBucket aws_s3_bucket", "plan S3 Control/ListTagsForResource aws_s3_bucket", "apply SQS/CreateQueue aws_sqs_queue"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("calls\n%q\nwant\n%q", got, want)
	}
	if got := readCalls(path, "plan"); got[1].Phase != "plan" {
		t.Errorf("a second plan's changes count as plan: %+v", got[1])
	}
}
