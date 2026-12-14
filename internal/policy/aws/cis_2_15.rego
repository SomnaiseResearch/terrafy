package cis_2_15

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

iam_roles := [r |
	some r in input.resource_changes
	r.type == "aws_iam_role"
]

role_attachments := [r |
	some r in input.resource_changes
	r.type in {"aws_iam_role_policy_attachment", "aws_iam_policy_attachment"}
]

default has_iam_role := false

default support_access_policy_attached := false

has_iam_role if {
	count(iam_roles) > 0
}

support_access_policy_attached if {
	some r in role_attachments
	some arn in _l(object.get(_after(r), "policy_arn", null))
	contains(lower(sprintf("%v", [arn])), "policy/awssupportaccess")
}

valid if {
	has_iam_role
	support_access_policy_attached
}

score := s if {
	points := [
		{"check": "has_iam_role", "weight": 30, "passed": has_iam_role},
		{"check": "support_access_policy_attached", "weight": 70, "passed": support_access_policy_attached},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_iam_role", "passed": has_iam_role, "severity": "low", "message": "At least one aws_iam_role must be defined to serve as the AWS Support role (CIS 2.15)", "control": "2.15"},
		{"check": "support_access_policy_attached", "passed": support_access_policy_attached, "severity": "low", "message": "The AWS managed policy AWSSupportAccess must be attached to a dedicated support role (CIS 2.15)", "control": "2.15"},
	]

	some c in all
	not c.passed
]
