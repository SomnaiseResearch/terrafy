package iamsim

import (
	"strings"
	"testing"
)

func TestNetworkRequirements(t *testing.T) {
	m, err := Load("testdata/network", "testdata")
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, r := range m.NetworkRequirements() {
		texts = append(texts, r.Text)
	}
	got := strings.Join(texts, "\n")
	for _, want := range []string{
		// S3 has a gateway endpoint and SQS an interface endpoint with
		// private DNS; KMS has one without private DNS, which the SDK
		// does not use; Secrets Manager has none.
		"aws_lambda_function.worker runs in aws_subnet.private[0], aws_subnet.private[1], without a route to a NAT gateway, and its VPC has no endpoint for kms, secretsmanager: its calls to them will time out.",
		"aws_lambda_function.public_fn runs in aws_subnet.public, without a route to a NAT gateway (a route to an internet gateway gives a Lambda function no internet access), and its VPC has no endpoint for s3",
		"aws_ecs_service.app runs its tasks in aws_subnet.private[0], aws_subnet.private[1], with no route to a NAT gateway, so a task there cannot pull its image from ECR (no endpoint for ecr.api), or send its logs with awslogs (no endpoint for logs).",
		"aws_ecs_service.web_private runs its tasks in aws_subnet.private[0], aws_subnet.private[1], with no route to a NAT gateway, so a task there cannot pull its image from a public registry",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, not := range []string{
		"aws_lambda_function.covered",  // only S3, through the gateway endpoint
		"aws_lambda_function.consumer", // its queue is polled, and decrypted, by the Lambda service
		"aws_lambda_function.nat_fn",   // a NAT gateway route
		"aws_ecs_service.web runs",     // public subnet with a public IP
		"sqs,", "sqs:",                 // the event source and the SQS endpoint
		"logs, ", "ec2", // used by the Lambda service, not the code
	} {
		if strings.Contains(got, not) {
			t.Errorf("%q reported:\n%s", not, got)
		}
	}
}
