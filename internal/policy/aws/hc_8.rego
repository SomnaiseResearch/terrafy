package hc_8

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

_blocks(o, k) := [b |
	some b in _l(object.get(o, k, null))
	is_object(b)
]

_get(o, k) := _l(object.get(o, k, null))

tables := [r |
	some r in input.resource_changes
	r.type == "aws_dynamodb_table"
]

default has_dynamodb_table := false

default tables_use_managed_encryption := false

default encryption_names_customer_key := false

default point_in_time_recovery_enabled := false

has_dynamodb_table if {
	count(tables) > 0
}

_block_enabled(r, block) if {
	some b in _blocks(_after(r), block)
	some v in _get(b, "enabled")
	v == true
}

tables_use_managed_encryption if {
	count(tables) > 0
	count([r |
		some r in tables
		not _block_enabled(r, "server_side_encryption")
	]) == 0
}

_names_key(r) if {
	some b in _blocks(_after(r), "server_side_encryption")
	some v in _get(b, "kms_key_arn")
	v != null
	v != ""
}

encryption_names_customer_key if {
	count(tables) > 0
	count([r |
		some r in tables
		not _names_key(r)
	]) == 0
}

point_in_time_recovery_enabled if {
	count(tables) > 0
	count([r |
		some r in tables
		not _block_enabled(r, "point_in_time_recovery")
	]) == 0
}

valid if {
	has_dynamodb_table
	tables_use_managed_encryption
	encryption_names_customer_key
	point_in_time_recovery_enabled
}

score := s if {
	points := [
		{"check": "has_dynamodb_table", "weight": 20, "passed": has_dynamodb_table},
		{"check": "tables_use_managed_encryption", "weight": 30, "passed": tables_use_managed_encryption},
		{"check": "encryption_names_customer_key", "weight": 20, "passed": encryption_names_customer_key},
		{"check": "point_in_time_recovery_enabled", "weight": 30, "passed": point_in_time_recovery_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_dynamodb_table", "passed": has_dynamodb_table, "severity": "medium", "message": "At least one aws_dynamodb_table must be defined (HC.8)", "control": "HC.8"},
		{"check": "tables_use_managed_encryption", "passed": tables_use_managed_encryption, "severity": "medium", "message": "Every DynamoDB table must declare server_side_encryption with enabled = true (HC.8)", "control": "HC.8"},
		{"check": "encryption_names_customer_key", "passed": encryption_names_customer_key, "severity": "medium", "message": "server_side_encryption must set kms_key_arn; the AWS-owned default key has no key policy or usage audit trail (HC.8)", "control": "HC.8"},
		{"check": "point_in_time_recovery_enabled", "passed": point_in_time_recovery_enabled, "severity": "medium", "message": "Every DynamoDB table must enable point_in_time_recovery (HC.8)", "control": "HC.8"},
	]

	some c in all
	not c.passed
]
