package iamsim

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequirements(t *testing.T) {
	m, err := Load("testdata/workloads", "testdata")
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	blocking := map[string]bool{}
	for _, r := range m.Requirements() {
		texts = append(texts, r.Text)
		blocking[r.Address] = blocking[r.Address] || r.Blocking
		if len(r.Files) == 0 {
			t.Errorf("no files for %s", r.Text)
		}
	}
	got := strings.Join(texts, "\n")
	for _, want := range []string{
		"aws_lambda_event_source_mapping.orders: aws_iam_role.worker may not sqs:DeleteMessage on aws_sqs_queue.orders, which Lambda needs to read from the queue.",
		"aws_lambda_event_source_mapping.orders: aws_iam_role.worker may not kms:Decrypt on aws_kms_key.queue, which Lambda needs to read the encrypted queue.",
		"aws_lambda_function.worker: aws_iam_role.worker may not ec2:CreateNetworkInterface, ec2:DescribeNetworkInterfaces, ec2:DescribeSubnets, ec2:DeleteNetworkInterface, ec2:AssignPrivateIpAddresses, ec2:UnassignPrivateIpAddresses on every resource",
		"aws_lambda_function.worker: aws_iam_role.worker may not sqs:SendMessage on aws_sqs_queue.dlq",
		"aws_sfn_state_machine.flow hands aws_iam_role.states to states.amazonaws.com, but the role's trust policy does not let that service assume it",
		"aws_ecs_task_definition.app: aws_iam_role.exec may not secretsmanager:GetSecretValue on aws_secretsmanager_secret.db, which the ECS agent needs to inject the secret.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, not := range []string{
		"logs:PutLogEvents",                // granted for the function's log group; the managed policy covers ECS
		"ecr:",                             // AmazonECSTaskExecutionRolePolicy pulls images
		"aws_lambda_function.worker hands", // Lambda may assume the worker role
		"sqs:ReceiveMessage",
	} {
		if strings.Contains(got, not) {
			t.Errorf("%q reported:\n%s", not, got)
		}
	}
	if !blocking["aws_sfn_state_machine.flow"] || blocking["aws_lambda_event_source_mapping.orders"] {
		t.Errorf("blocking: %v", blocking)
	}
}

func TestLogsRequirementNamesTheGroup(t *testing.T) {
	dir := t.TempDir()
	src := `resource "aws_iam_role" "fn" {
  name               = "fn"
  assume_role_policy = jsonencode({ Version = "2012-10-17", Statement = [{ Effect = "Allow", Action = "sts:AssumeRole", Principal = { Service = "lambda.amazonaws.com" } }] })
}

resource "aws_lambda_function" "fn" {
  function_name = "fn"
  role          = aws_iam_role.fn.arn
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	reqs := m.Requirements()
	if len(reqs) != 1 || reqs[0].Text != "aws_lambda_function.fn: aws_iam_role.fn may not logs:PutLogEvents on the log group /aws/lambda/fn, which the function needs to write its logs. Grant it in the role's policy, unless a policy outside this module does." {
		t.Errorf("%+v", reqs)
	}
}
