package cis_2_8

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

default minimum_length_at_least_14 := false

has_password_policy if {
	count(password_policies) > 0
}

_length_ok(r) if {
	some v in _attr(r, "minimum_password_length")
	to_number(v) >= 14
}

minimum_length_at_least_14 if {
	count(password_policies) > 0
	count([r |
		some r in password_policies
		not _length_ok(r)
	]) == 0
}

valid if {
	has_password_policy
	minimum_length_at_least_14
}

score := s if {
	points := [
		{"check": "has_password_policy", "weight": 30, "passed": has_password_policy},
		{"check": "minimum_length_at_least_14", "weight": 70, "passed": minimum_length_at_least_14},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_password_policy", "passed": has_password_policy, "severity": "medium", "message": "An aws_iam_account_password_policy resource must be defined (CIS 2.8)", "control": "2.8"},
		{"check": "minimum_length_at_least_14", "passed": minimum_length_at_least_14, "severity": "medium", "message": "minimum_password_length must be 14 or greater (CIS 2.8)", "control": "2.8"},
	]

	some c in all
	not c.passed
]
