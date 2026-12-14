package hc_9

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

streams := [r |
	some r in input.resource_changes
	r.type == "aws_kinesis_stream"
]

default has_kinesis_stream := false

default streams_encrypted_with_kms := false

default streams_name_a_key := false

has_kinesis_stream if {
	count(streams) > 0
}

_kms_encryption(r) if {
	some v in _attr(r, "encryption_type")
	upper(sprintf("%v", [v])) == "KMS"
}

streams_encrypted_with_kms if {
	count(streams) > 0
	count([r |
		some r in streams
		not _kms_encryption(r)
	]) == 0
}

_names_key(r) if {
	some v in _attr(r, "kms_key_id")
	v != null
	v != ""
}

streams_name_a_key if {
	count(streams) > 0
	count([r |
		some r in streams
		not _names_key(r)
	]) == 0
}

valid if {
	has_kinesis_stream
	streams_encrypted_with_kms
	streams_name_a_key
}

score := s if {
	points := [
		{"check": "has_kinesis_stream", "weight": 25, "passed": has_kinesis_stream},
		{"check": "streams_encrypted_with_kms", "weight": 45, "passed": streams_encrypted_with_kms},
		{"check": "streams_name_a_key", "weight": 30, "passed": streams_name_a_key},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_kinesis_stream", "passed": has_kinesis_stream, "severity": "medium", "message": "At least one aws_kinesis_stream must be defined (HC.9)", "control": "HC.9"},
		{"check": "streams_encrypted_with_kms", "passed": streams_encrypted_with_kms, "severity": "medium", "message": "Every Kinesis stream must set encryption_type = \"KMS\"; the default NONE leaves records in plaintext (HC.9)", "control": "HC.9"},
		{"check": "streams_name_a_key", "passed": streams_name_a_key, "severity": "medium", "message": "Every Kinesis stream must set kms_key_id (HC.9)", "control": "HC.9"},
	]

	some c in all
	not c.passed
]
