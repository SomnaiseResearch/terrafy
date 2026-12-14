package cis_4_5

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

_refs(v, t) := {m[1] |
	some m in regex.find_all_string_submatch_n(
		sprintf(`%s\.([A-Za-z0-9_-]+)`, [t]),
		sprintf("%v", [v]),
		-1,
	)
}

trails := [r |
	some r in input.resource_changes
	r.type == "aws_cloudtrail"
]

kms_keys := [r |
	some r in input.resource_changes
	r.type == "aws_kms_key"
]

default has_cloudtrail := false

default trails_encrypted_with_kms := false

default customer_managed_key_defined := false

has_cloudtrail if {
	count(trails) > 0
}

_kms_set(r) if {
	some v in _attr(r, "kms_key_id")
	v != null
	v != ""
}

trails_encrypted_with_kms if {
	count(trails) > 0
	count([r |
		some r in trails
		not _kms_set(r)
	]) == 0
}

customer_managed_key_defined if {
	count(kms_keys) > 0
	some t in trails
	some n in _refs(object.get(_after(t), "kms_key_id", ""), "aws_kms_key")
	some k in kms_keys
	k.name == n
}

valid if {
	has_cloudtrail
	trails_encrypted_with_kms
	customer_managed_key_defined
}

score := s if {
	points := [
		{"check": "has_cloudtrail", "weight": 25, "passed": has_cloudtrail},
		{"check": "trails_encrypted_with_kms", "weight": 55, "passed": trails_encrypted_with_kms},
		{"check": "customer_managed_key_defined", "weight": 20, "passed": customer_managed_key_defined},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_cloudtrail", "passed": has_cloudtrail, "severity": "high", "message": "An aws_cloudtrail resource must be defined (CIS 4.5)", "control": "4.5"},
		{"check": "trails_encrypted_with_kms", "passed": trails_encrypted_with_kms, "severity": "high", "message": "Every trail must set kms_key_id so log files are encrypted with SSE-KMS (CIS 4.5)", "control": "4.5"},
		{"check": "customer_managed_key_defined", "passed": customer_managed_key_defined, "severity": "medium", "message": "The trail must reference a customer managed aws_kms_key rather than an AWS managed key (CIS 4.5)", "control": "4.5"},
	]

	some c in all
	not c.passed
]
