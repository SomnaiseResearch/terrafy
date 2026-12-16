package terraform

import (
	"encoding/json"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
)

const explainPlanJSON = `{
 "format_version": "1.2",
 "terraform_version": "1.9.8",
 "variables": {"env": {"value": "prod"}},
 "planned_values": {"root_module": {"resources": [
  {"address": "aws_lambda_function.fn", "mode": "managed", "type": "aws_lambda_function", "name": "fn", "values": {"function_name": "fn", "memory_size": 256}},
  {"address": "aws_sqs_queue.q[0]", "mode": "managed", "type": "aws_sqs_queue", "name": "q", "index": 0, "values": {"name": "q0"}},
  {"address": "aws_sqs_queue.q[1]", "mode": "managed", "type": "aws_sqs_queue", "name": "q", "index": 1, "values": {"name": "q1"}}
 ]}},
 "resource_changes": [
  {"address": "aws_iam_role.fn", "mode": "managed", "type": "aws_iam_role", "name": "fn", "change": {"actions": ["create"], "before": null,
   "after": {"name": "fn"}, "after_unknown": {"arn": true, "id": true}, "before_sensitive": false, "after_sensitive": {}}},
  {"address": "aws_lambda_function.fn", "mode": "managed", "type": "aws_lambda_function", "name": "fn", "change": {"actions": ["create"], "before": null,
   "after": {"function_name": "fn", "memory_size": 256}, "after_unknown": {"arn": true, "role": true}, "before_sensitive": false, "after_sensitive": {}}},
  {"address": "aws_iam_policy.p", "mode": "managed", "type": "aws_iam_policy", "name": "p", "change": {"actions": ["update"],
   "before": {"name": "p", "policy": "{\"Version\":\"2012-10-17\",\"Statement\":[{\"Effect\":\"Allow\",\"Action\":[\"s3:GetObject\"],\"Resource\":\"*\"}]}"},
   "after": {"name": "p", "policy": "{\"Statement\":[{\"Action\":\"s3:GetObject\",\"Effect\":\"Allow\",\"Resource\":\"*\"}],\"Version\":\"2012-10-17\"}"},
   "after_unknown": {}, "before_sensitive": {}, "after_sensitive": {}}},
  {"address": "aws_db_instance.db", "mode": "managed", "type": "aws_db_instance", "name": "db", "change": {"actions": ["delete", "create"],
   "before": {"storage_encrypted": false, "password": "hunter2"}, "after": {"storage_encrypted": true, "password": "hunter2"},
   "after_unknown": {"id": true}, "before_sensitive": {"password": true}, "after_sensitive": {"password": true}, "replace_paths": [["storage_encrypted"]]}}
 ],
 "configuration": {"root_module": {"resources": [
  {"address": "aws_iam_role.fn", "mode": "managed", "type": "aws_iam_role", "name": "fn", "expressions": {"name": {"constant_value": "fn"}}},
  {"address": "aws_lambda_function.fn", "mode": "managed", "type": "aws_lambda_function", "name": "fn",
   "expressions": {"role": {"references": ["aws_iam_role.fn.arn", "aws_iam_role.fn"]}, "function_name": {"constant_value": "fn"}}}
 ]}}
}`

func explainPlan(t *testing.T) *tfjson.Plan {
	t.Helper()
	var p tfjson.Plan
	if err := json.Unmarshal([]byte(explainPlanJSON), &p); err != nil {
		t.Fatal(err)
	}
	return &p
}

func TestExplainResource(t *testing.T) {
	p := explainPlan(t)
	e, err := ExplainResource(p, "aws_lambda_function.fn")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.UnknownBecause["role"], ";"); got != "aws_iam_role.fn is created in this plan, so arn is set at apply" {
		t.Errorf("unknown because %q", got)
	}
	if strings.Join(e.Reads, ",") != "aws_iam_role.fn" {
		t.Errorf("reads %v", e.Reads)
	}
	role, _ := ExplainResource(p, "aws_iam_role.fn")
	if strings.Join(role.ReadBy, ",") != "aws_lambda_function.fn" {
		t.Errorf("read by %v", role.ReadBy)
	}
	db, _ := ExplainResource(p, "aws_db_instance.db")
	if db.Action != "replace" || len(db.Diffs) != 2 {
		t.Fatalf("db: %+v", db)
	}
	for _, d := range db.Diffs {
		if d.Path == "storage_encrypted" && (!d.Forces || d.Before != "false" || d.After != "true") {
			t.Errorf("storage_encrypted: %+v", d)
		}
		if strings.Contains(d.Before+d.After, "hunter2") {
			t.Errorf("a secret is shown: %+v", d)
		}
	}
	if _, err := ExplainResource(p, "aws_s3_bucket.none"); err == nil {
		t.Error("an address without a change was explained")
	}
}

func TestFormattingOnly(t *testing.T) {
	if got := strings.Join(FormattingOnly(explainPlan(t)), "|"); got != "aws_iam_policy.p (policy)" {
		t.Fatalf("formatting only: %q", got)
	}
}

func TestEvalInPlan(t *testing.T) {
	p := explainPlan(t)
	for expr, want := range map[string]string{
		`var.env`:                                 `"prod"`,
		`aws_lambda_function.fn.memory_size * 2`:  `512`,
		`length(aws_sqs_queue.q)`:                 `2`,
		`aws_sqs_queue.q[1].name`:                 `"q1"`,
		`"${var.env}-${aws_sqs_queue.q[0].name}"`: `"prod-q0"`,
		`aws_lambda_function.fn.arn`:              `(known after apply)`,
	} {
		got, notes, err := EvalInPlan(p, expr)
		if err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", expr, got, err, want)
		}
		if want == "(known after apply)" && (len(notes) != 1 || !strings.Contains(notes[0], "aws_lambda_function.fn is created in this plan")) {
			t.Errorf("%s notes %v", expr, notes)
		}
	}
}
