package cis_2_21

import future.keywords.if
import future.keywords.in

default valid := false

default score := 0

default violations := []

_l(x) := x if {
	is_array(x)
}

_l(x) := [] if {
	is_null(x)
}

_l(x) := [x] if {
	not is_array(x)
	not is_null(x)
}

_after(r) := object.get(r, ["change", "after"], {})

_doc(s) := d if {
	startswith(s, "${jsonencode(")
	endswith(s, ")}")
	d := json.unmarshal(substring(s, 13, count(s) - 15))
}

_doc(s) := d if {
	not startswith(s, "${")
	d := json.unmarshal(s)
}

_field(o, name) := v if {
	v := object.get(o, name, null)
	v != null
}

_field(o, name) := v if {
	object.get(o, name, null) == null
	v := object.get(o, lower(name), null)
	v != null
}

_statements(s) := [st |
	some st in _l(_field(_doc(s), "Statement"))
	is_object(st)
]

_allows(st) if {
	lower(sprintf("%v", [_field(st, "Effect")])) == "allow"
}

_principal_wildcard(st) if {
	p := _field(st, "Principal")
	is_string(p)
	trim_space(p) == "*"
}

_principal_wildcard(st) if {
	p := _field(st, "Principal")
	is_object(p)
	some v in _l(_field(p, "AWS"))
	trim_space(sprintf("%v", [v])) == "*"
}

_unconditional(st) if {
	not _field(st, "Condition")
}

_unconditional(st) if {
	c := _field(st, "Condition")
	is_object(c)
	count(c) == 0
}

_public_statement(st) if {
	_allows(st)
	_principal_wildcard(st)
	_unconditional(st)
}

_policy_attr := {
	"aws_s3_bucket_policy": "policy",
	"aws_sqs_queue_policy": "policy",
	"aws_sqs_queue": "policy",
	"aws_sns_topic_policy": "policy",
	"aws_sns_topic": "policy",
	"aws_kms_key": "policy",
	"aws_ecr_repository_policy": "policy",
	"aws_secretsmanager_secret_policy": "policy",
	"aws_efs_file_system_policy": "policy",
	"aws_api_gateway_rest_api": "policy",
	"aws_glacier_vault": "access_policy",
	"aws_opensearch_domain": "access_policies",
	"aws_elasticsearch_domain": "access_policies",
}

resource_policies := [doc |
	some r in input.resource_changes
	attr := _policy_attr[r.type]
	doc := sprintf("%v", [object.get(_after(r), attr, "")])
	doc != ""
]

assume_role_policies := [doc |
	some r in input.resource_changes
	r.type == "aws_iam_role"
	doc := sprintf("%v", [object.get(_after(r), "assume_role_policy", "")])
	doc != ""
]

lambda_permissions := [r |
	some r in input.resource_changes
	r.type == "aws_lambda_permission"
]

default no_public_resource_policy := false

default no_public_assume_role_policy := false

default no_wildcard_lambda_permission := false

_has_public_resource_policy if {
	some doc in resource_policies
	some st in _statements(doc)
	_public_statement(st)
}

_has_public_resource_policy if {
	some doc in resource_policies
	count(_statements(doc)) == 0
	regex.match(`(?i)"effect"\s*:\s*"allow"`, doc)
	regex.match(`(?i)"principal"\s*:\s*"\*"`, doc)
	not regex.match(`(?i)"condition"\s*:`, doc)
}

no_public_resource_policy if {
	not _has_public_resource_policy
}

_has_public_assume_role_policy if {
	some doc in assume_role_policies
	some st in _statements(doc)
	_allows(st)
	_principal_wildcard(st)
}

no_public_assume_role_policy if {
	not _has_public_assume_role_policy
}

_has_wildcard_lambda_permission if {
	some r in lambda_permissions
	some p in _l(object.get(_after(r), "principal", null))
	trim_space(sprintf("%v", [p])) == "*"
	count(_l(object.get(_after(r), "source_arn", null))) == 0
	count(_l(object.get(_after(r), "source_account", null))) == 0
}

no_wildcard_lambda_permission if {
	not _has_wildcard_lambda_permission
}

valid if {
	no_public_resource_policy
	no_public_assume_role_policy
	no_wildcard_lambda_permission
}

score := s if {
	points := [
		{"check": "no_public_resource_policy", "weight": 55, "passed": no_public_resource_policy},
		{"check": "no_public_assume_role_policy", "weight": 25, "passed": no_public_assume_role_policy},
		{"check": "no_wildcard_lambda_permission", "weight": 20, "passed": no_wildcard_lambda_permission},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "no_public_resource_policy", "passed": no_public_resource_policy, "severity": "critical", "message": "A resource-based policy allows \"Principal\": \"*\" without a restricting Condition, exposing the resource to every AWS principal (CIS 2.21)", "control": "2.21"},
		{"check": "no_public_assume_role_policy", "passed": no_public_assume_role_policy, "severity": "high", "message": "An IAM role trust policy allows any principal to assume the role (CIS 2.21)", "control": "2.21"},
		{"check": "no_wildcard_lambda_permission", "passed": no_wildcard_lambda_permission, "severity": "high", "message": "An aws_lambda_permission grants invoke rights to principal \"*\" without source_arn or source_account (CIS 2.21)", "control": "2.21"},
	]

	some c in all
	not c.passed
]
