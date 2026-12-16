package tftools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/iamref"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

func iamSimEnv(t *testing.T) (*Engine, *tools.Env) {
	t.Helper()
	root := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "iamsim", "testdata", "app", "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.tf"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(root, t.TempDir(), config.Defaults(), nil)
	return e, &tools.Env{Root: root, WorkDir: root, OutputLimit: 1 << 20}
}

func TestIAMSimulateTool(t *testing.T) {
	e, env := iamSimEnv(t)
	res := IAMSimulateTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"principal":"aws_iam_role.worker","actions":["sqs:ReceiveMessage","kms:Decrypt"]}`))
	if res.IsError {
		t.Fatal(res.Content)
	}
	for _, want := range []string{
		"Offline simulation of . (region eu-central-1, account not known statically).",
		"ALLOWED: aws_iam_role.worker sqs:ReceiveMessage on aws_sqs_queue.orders (aws_iam_role_policy.worker, statement 1)",
		"DENIED: aws_iam_role.worker sqs:ReceiveMessage on aws_sqs_queue.other",
		"DENIED: aws_iam_role.worker kms:Decrypt on aws_kms_key.data",
		"the key policy neither allows the principal",
		"ALLOWED: aws_iam_role.worker kms:Decrypt on aws_kms_key.open",
		"2 allowed, 2 denied.",
	} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
}

func TestIAMSimulateSummary(t *testing.T) {
	if os.Getenv("TERRAFY_IAMREF_IT") == "" {
		// Without the live reference the wildcards stay as written.
		old := iamref.BaseURL
		iamref.BaseURL = "http://127.0.0.1:1/"
		defer func() { iamref.BaseURL = old }()
	}
	e, env := iamSimEnv(t)
	res := IAMSimulateTool{E: e}.Run(context.Background(), env, json.RawMessage(`{"principal":"aws_iam_role.worker"}`))
	if res.IsError {
		t.Fatal(res.Content)
	}
	for _, want := range []string{
		"aws_iam_role.worker (role arn:aws:iam::{{account}}:role/app-prod-worker)",
		"assumed by: Service:lambda.amazonaws.com",
		"sqs:ReceiveMessage, sqs:DeleteMessage, sqs:GetQueueAttributes on aws_sqs_queue.orders [aws_iam_role_policy.worker, statement 1]",
		"s3:GetObject, s3:DeleteObject on aws_s3_bucket.data/* [aws_iam_role_policy.worker, statement 2]",
		"permissions boundary allows at most:",
	} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
	// The boundary leaves no dynamodb action, so the grant is not broad.
	if strings.Contains(res.Content, "broad grants") {
		t.Errorf("a grant the boundary blocks is called broad:\n%s", res.Content)
	}
	if os.Getenv("TERRAFY_IAMREF_IT") != "" && !strings.Contains(res.Content, "dynamodb:*: ") {
		t.Errorf("wildcard not expanded:\n%s", res.Content)
	}
	t.Log(res.Content)
}
