package hc_5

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

log_groups := [r |
	some r in input.resource_changes
	r.type == "aws_cloudwatch_log_group"
]

default has_log_group := false

default log_groups_have_retention := false

default log_groups_encrypted_with_kms := false

has_log_group if {
	count(log_groups) > 0
}

_retention_set(r) if {
	some v in _attr(r, "retention_in_days")
	to_number(v) > 0
}

log_groups_have_retention if {
	count(log_groups) > 0
	count([r |
		some r in log_groups
		not _retention_set(r)
	]) == 0
}

_kms_set(r) if {
	some v in _attr(r, "kms_key_id")
	v != null
	v != ""
}

log_groups_encrypted_with_kms if {
	count(log_groups) > 0
	count([r |
		some r in log_groups
		not _kms_set(r)
	]) == 0
}

valid if {
	has_log_group
	log_groups_have_retention
	log_groups_encrypted_with_kms
}

score := s if {
	points := [
		{"check": "has_log_group", "weight": 25, "passed": has_log_group},
		{"check": "log_groups_have_retention", "weight": 40, "passed": log_groups_have_retention},
		{"check": "log_groups_encrypted_with_kms", "weight": 35, "passed": log_groups_encrypted_with_kms},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_log_group", "passed": has_log_group, "severity": "medium", "message": "At least one aws_cloudwatch_log_group must be defined (HC.5)", "control": "HC.5"},
		{"check": "log_groups_have_retention", "passed": log_groups_have_retention, "severity": "medium", "message": "Every CloudWatch log group must set retention_in_days; otherwise log data is kept indefinitely (HC.5)", "control": "HC.5"},
		{"check": "log_groups_encrypted_with_kms", "passed": log_groups_encrypted_with_kms, "severity": "medium", "message": "Every CloudWatch log group must set kms_key_id so stored events are encrypted with a customer managed key (HC.5)", "control": "HC.5"},
	]

	some c in all
	not c.passed
]
