package cis_2_14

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

_vals(st, key) := {lower(sprintf("%v", [v])) |
	some v in _l(_field(st, key))
}

_allows(st) if {
	lower(sprintf("%v", [_field(st, "Effect")])) == "allow"
}

policy_documents := [doc |
	some r in input.resource_changes
	r.type in {
		"aws_iam_policy",
		"aws_iam_role_policy",
		"aws_iam_group_policy",
		"aws_iam_user_policy",
	}
	doc := sprintf("%v", [object.get(_after(r), "policy", "")])
]

policy_attachments := [r |
	some r in input.resource_changes
	r.type in {
		"aws_iam_role_policy_attachment",
		"aws_iam_user_policy_attachment",
		"aws_iam_group_policy_attachment",
		"aws_iam_policy_attachment",
	}
]

default no_wildcard_admin_statement := false

default no_administrator_access_attachment := false

_admin_statement(st) if {
	_allows(st)
	"*" in _vals(st, "Action")
	"*" in _vals(st, "Resource")
}

_has_admin_statement if {
	some doc in policy_documents
	some st in _statements(doc)
	_admin_statement(st)
}

_has_admin_statement if {
	some doc in policy_documents
	count(_statements(doc)) == 0
	regex.match(`(?i)"effect"\s*:\s*"allow"`, doc)
	regex.match(`(?i)"action"\s*:\s*(\[\s*)?"\*"`, doc)
	regex.match(`(?i)"resource"\s*:\s*(\[\s*)?"\*"`, doc)
}

no_wildcard_admin_statement if {
	not _has_admin_statement
}

_attaches_administrator_access if {
	some r in policy_attachments
	some arn in _l(object.get(_after(r), "policy_arn", null))
	contains(lower(sprintf("%v", [arn])), "policy/administratoraccess")
}

no_administrator_access_attachment if {
	not _attaches_administrator_access
}

valid if {
	no_wildcard_admin_statement
	no_administrator_access_attachment
}

score := s if {
	points := [
		{"check": "no_wildcard_admin_statement", "weight": 60, "passed": no_wildcard_admin_statement},
		{"check": "no_administrator_access_attachment", "weight": 40, "passed": no_administrator_access_attachment},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "no_wildcard_admin_statement", "passed": no_wildcard_admin_statement, "severity": "critical", "message": "No IAM policy may allow Action \"*\" on Resource \"*\"; scope policies to the actions and resources actually required (CIS 2.14)", "control": "2.14"},
		{"check": "no_administrator_access_attachment", "passed": no_administrator_access_attachment, "severity": "critical", "message": "The AWS managed AdministratorAccess policy must not be attached to any principal (CIS 2.14)", "control": "2.14"},
	]

	some c in all
	not c.passed
]
