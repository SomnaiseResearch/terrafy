package audit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// cloudTrailFixture has the shape of aws cloudtrail lookup-events output
// (AWS CLI v2, ISO times): a Terraform apply, a console change and a
// read-only call.
const cloudTrailFixture = `{
  "Events": [
    {
      "EventId": "1",
      "EventName": "DescribeSecurityGroups",
      "ReadOnly": "true",
      "EventTime": "2026-12-15T15:00:00+00:00",
      "CloudTrailEvent": "{\"userIdentity\":{\"type\":\"AssumedRole\",\"arn\":\"arn:aws:sts::123456789012:assumed-role/ReadOnly/bot\"},\"userAgent\":\"aws-cli/2.15.0\",\"readOnly\":true}"
    },
    {
      "EventId": "2",
      "EventName": "AuthorizeSecurityGroupIngress",
      "ReadOnly": "false",
      "EventTime": "2026-12-15T14:02:11+00:00",
      "Username": "alice",
      "CloudTrailEvent": "{\"userIdentity\":{\"type\":\"AssumedRole\",\"arn\":\"arn:aws:sts::123456789012:assumed-role/Admin/alice\"},\"userAgent\":\"AWS Internal\",\"sourceIPAddress\":\"203.0.113.5\",\"readOnly\":false,\"sessionCredentialFromConsole\":\"true\"}"
    },
    {
      "EventId": "3",
      "EventName": "CreateSecurityGroup",
      "ReadOnly": "false",
      "EventTime": "2026-12-01T09:00:00+00:00",
      "CloudTrailEvent": "{\"userIdentity\":{\"type\":\"AssumedRole\",\"arn\":\"arn:aws:sts::123456789012:assumed-role/ci/terraform\"},\"userAgent\":\"APN/1.0 HashiCorp/1.0 Terraform/1.13.1 (+https://www.terraform.io) terraform-provider-aws/6.2.0 (+https://registry.terraform.io/providers/hashicorp/aws)\",\"sourceIPAddress\":\"198.51.100.7\",\"readOnly\":false}"
    }
  ]
}`

func TestCloudTrail(t *testing.T) {
	var calls [][]string
	run := func(_ context.Context, args []string) ([]byte, error) {
		calls = append(calls, args)
		if strings.Contains(strings.Join(args, " "), "AttributeValue=sg-0123") {
			return []byte(cloudTrailFixture), nil
		}
		return []byte(`{"Events":[]}`), nil
	}
	q := Query{Cloud: "aws", Names: []string{"my-sg", "sg-0123"}, Region: "eu-central-1", Profile: "audit"}
	events, err := Changes(context.Background(), run, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || !strings.Contains(strings.Join(calls[0], " "), "AttributeValue=my-sg") || !strings.Contains(strings.Join(calls[1], " "), "--region eu-central-1 --profile audit") {
		t.Errorf("calls: %q", calls)
	}
	if len(events) != 2 || events[0].Action != "AuthorizeSecurityGroupIngress" || events[1].Via != "Terraform" {
		t.Fatalf("events: %+v", events)
	}
	last, ok := LastOutside(events)
	if !ok || last.Who != "arn:aws:sts::123456789012:assumed-role/Admin/alice" || last.Via != "console" || last.From != "203.0.113.5" {
		t.Errorf("last: %+v", last)
	}
	if got := last.String(); got != "arn:aws:sts::123456789012:assumed-role/Admin/alice via console, AuthorizeSecurityGroupIngress on 2026-12-15 14:02 UTC from 203.0.113.5" {
		t.Errorf("String() = %q", got)
	}
}

// TestCloudTrailEpochTimes: the AWS CLI version 1 prints times as seconds.
func TestCloudTrailEpochTimes(t *testing.T) {
	events, err := parseCloudTrail([]byte(`{"Events":[{"EventName":"PutBucketPolicy","ReadOnly":"false","EventTime":1765807331.0,"Username":"bob","CloudTrailEvent":"{\"userAgent\":\"Boto3/1.35.0 Python/3.12\"}"}]}`))
	if err != nil || len(events) != 1 {
		t.Fatalf("%v %+v", err, events)
	}
	if e := events[0]; e.Who != "bob" || e.Via != "SDK (Python)" || !e.Time.Equal(time.Unix(1765807331, 0)) {
		t.Errorf("%+v", e)
	}
}

func TestActivityLog(t *testing.T) {
	out := `[
  {"caller":"alice@contoso.com","eventTimestamp":"2026-12-15T14:02:11.1234567Z","operationName":{"value":"Microsoft.Network/networkSecurityGroups/securityRules/write"},"status":{"value":"Started"},"claims":{"appid":"c44b4083-3bb0-49c1-b47d-974e53cbdf3c"}},
  {"caller":"alice@contoso.com","eventTimestamp":"2026-12-15T14:02:13.1234567Z","operationName":{"value":"Microsoft.Network/networkSecurityGroups/securityRules/write"},"status":{"value":"Succeeded"},"httpRequest":{"clientIpAddress":"203.0.113.9"},"claims":{"appid":"c44b4083-3bb0-49c1-b47d-974e53cbdf3c"}},
  {"caller":"sp-ci","eventTimestamp":"2026-12-10T08:00:00Z","operationName":{"value":"Microsoft.Network/networkSecurityGroups/read"},"status":{"value":"Succeeded"}}
]`
	run := func(_ context.Context, args []string) ([]byte, error) {
		if args[0] != "az" || args[len(args)-3] != "90d" {
			return nil, errors.New("unexpected command " + strings.Join(args, " "))
		}
		return []byte(out), nil
	}
	events, err := Changes(context.Background(), run, Query{Cloud: "azure", Names: []string{"/subscriptions/x/resourceGroups/rg/providers/Microsoft.Network/networkSecurityGroups/web"}, Days: 120})
	if err != nil || len(events) != 1 {
		t.Fatalf("%v %+v", err, events)
	}
	if e := events[0]; e.Who != "alice@contoso.com" || e.Via != "the Azure portal" || e.From != "203.0.113.9" || e.Time.Second() != 13 {
		t.Errorf("%+v", e)
	}
}

func TestGCPAudit(t *testing.T) {
	out := `[
  {"timestamp":"2026-12-15T14:02:11.5Z","protoPayload":{"methodName":"v1.compute.firewalls.patch","authenticationInfo":{"principalEmail":"alice@example.com"},"requestMetadata":{"callerIp":"203.0.113.7","callerSuppliedUserAgent":"Mozilla/5.0 (Macintosh)"}}},
  {"timestamp":"2026-12-01T09:00:00Z","protoPayload":{"methodName":"v1.compute.firewalls.insert","authenticationInfo":{"principalEmail":"ci@acme.iam.gserviceaccount.com"},"requestMetadata":{"callerSuppliedUserAgent":"Terraform/1.13.1 (+https://www.terraform.io) Terraform-Plugin-SDK/2.10.1 terraform-provider-google/6.10.0"}}}
]`
	var got []string
	run := func(_ context.Context, args []string) ([]byte, error) {
		got = args
		return []byte(out), nil
	}
	events, err := Changes(context.Background(), run, Query{Cloud: "gcp", Names: NamesFrom("gcp", map[string]any{"id": "projects/acme/global/firewalls/allow-ssh", "name": "allow-ssh"}), Project: "acme"})
	if err != nil || len(events) != 2 {
		t.Fatalf("%v %+v", err, events)
	}
	if !strings.Contains(strings.Join(got, " "), `protoPayload.resourceName:"projects/acme/global/firewalls/allow-ssh"`) || got[len(got)-1] != "acme" {
		t.Errorf("command %q", got)
	}
	last, _ := LastOutside(events)
	if last.Who != "alice@example.com" || last.Via != "console" || events[1].Via != "Terraform" {
		t.Errorf("%+v", events)
	}
}

func TestNamesAndClouds(t *testing.T) {
	if CloudOf("aws_security_group") != "aws" || CloudOf("azurerm_storage_account") != "azure" || CloudOf("google_compute_firewall") != "gcp" || CloudOf("random_id") != "" {
		t.Error("CloudOf")
	}
	names := NamesFrom("aws", map[string]any{"id": "sg-1", "name": "web", "arn": "arn:aws:ec2:eu-central-1:1:security-group/sg-1", "tags": map[string]any{}})
	if strings.Join(names, ",") != "sg-1,web,arn:aws:ec2:eu-central-1:1:security-group/sg-1" {
		t.Errorf("aws names %v", names)
	}
	names = NamesFrom("gcp", map[string]any{"self_link": "https://www.googleapis.com/compute/v1/projects/p/global/networks/n"})
	if len(names) != 1 || names[0] != "projects/p/global/networks/n" {
		t.Errorf("gcp names %v", names)
	}
	for ua, want := range map[string]string{
		"aws-cli/2.15.0 Python/3.11":             "AWS CLI",
		"cloudformation.amazonaws.com":           "CloudFormation",
		"aws-sdk-go-v2/1.30.0 os/linux":          "SDK (Go)",
		"OpenTofu/1.9.0 terraform-provider-aws/": "OpenTofu",
		"":                                       "unknown client",
		"lambda.amazonaws.com":                   "AWS service lambda.amazonaws.com",
	} {
		if got := awsClient(ua); got != want {
			t.Errorf("awsClient(%q) = %q, want %q", ua, got, want)
		}
	}
}

// TestChangesReportsErrors: a CLI that fails for every name is an error,
// a log without events is none.
func TestChangesReportsErrors(t *testing.T) {
	fail := func(context.Context, []string) ([]byte, error) { return nil, errors.New("AccessDenied") }
	if _, err := Changes(context.Background(), fail, Query{Cloud: "aws", Names: []string{"a"}}); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Errorf("err %v", err)
	}
	empty := func(context.Context, []string) ([]byte, error) { return []byte(`{"Events":[]}`), nil }
	if ev, err := Changes(context.Background(), empty, Query{Cloud: "aws", Names: []string{"a"}}); err != nil || len(ev) != 0 {
		t.Errorf("%v %v", ev, err)
	}
}
