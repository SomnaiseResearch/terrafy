package cis_2_9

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

_attr(r, k) := _l(object.get(_after(r), k, null))

password_policies := [r |
	some r in input.resource_changes
	r.type == "aws_iam_account_password_policy"
]

default has_password_policy := false

default password_reuse_prevented := false

has_password_policy if {
	count(password_policies) > 0
}

_reuse_ok(r) if {
	some v in _attr(r, "password_reuse_prevention")
	to_number(v) >= 24
}

password_reuse_prevented if {
	count(password_policies) > 0
	count([r |
		some r in password_policies
		not _reuse_ok(r)
	]) == 0
}

valid if {
	has_password_policy
	password_reuse_prevented
}

score := s if {
	points := [
		{"check": "has_password_policy", "weight": 30, "passed": has_password_policy},
		{"check": "password_reuse_prevented", "weight": 70, "passed": password_reuse_prevented},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_password_policy", "passed": has_password_policy, "severity": "medium", "message": "An aws_iam_account_password_policy resource must be defined (CIS 2.9)", "control": "2.9"},
		{"check": "password_reuse_prevented", "passed": password_reuse_prevented, "severity": "medium", "message": "password_reuse_prevention must be 24 or greater (CIS 2.9)", "control": "2.9"},
	]

	some c in all
	not c.passed
]
