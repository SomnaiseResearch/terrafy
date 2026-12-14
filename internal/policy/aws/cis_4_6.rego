package cis_4_6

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

kms_keys := [r |
	some r in input.resource_changes
	r.type == "aws_kms_key"
]

_symmetric(r) if {
	count(_attr(r, "customer_master_key_spec")) == 0
	count(_attr(r, "key_usage")) == 0
}

_symmetric(r) if {
	some spec in _attr(r, "customer_master_key_spec")
	upper(sprintf("%v", [spec])) == "SYMMETRIC_DEFAULT"
}

_symmetric(r) if {
	count(_attr(r, "customer_master_key_spec")) == 0
	some usage in _attr(r, "key_usage")
	upper(sprintf("%v", [usage])) == "ENCRYPT_DECRYPT"
}

symmetric_keys := [r |
	some r in kms_keys
	_symmetric(r)
]

default has_kms_key := false

default symmetric_keys_rotate := false

has_kms_key if {
	count(kms_keys) > 0
}

_rotation_on(r) if {
	some v in _attr(r, "enable_key_rotation")
	v == true
}

symmetric_keys_rotate if {
	count(kms_keys) > 0
	count([r |
		some r in symmetric_keys
		not _rotation_on(r)
	]) == 0
}

valid if {
	has_kms_key
	symmetric_keys_rotate
}

score := s if {
	points := [
		{"check": "has_kms_key", "weight": 25, "passed": has_kms_key},
		{"check": "symmetric_keys_rotate", "weight": 75, "passed": symmetric_keys_rotate},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_kms_key", "passed": has_kms_key, "severity": "medium", "message": "At least one aws_kms_key resource must be defined (CIS 4.6)", "control": "4.6"},
		{"check": "symmetric_keys_rotate", "passed": symmetric_keys_rotate, "severity": "medium", "message": "Every symmetric customer managed key must set enable_key_rotation = true (CIS 4.6)", "control": "4.6"},
	]

	some c in all
	not c.passed
]
