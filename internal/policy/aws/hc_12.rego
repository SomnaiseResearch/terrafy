package hc_12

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

replication_groups := [r |
	some r in input.resource_changes
	r.type == "aws_elasticache_replication_group"
]

default has_replication_group := false

default at_rest_encryption_enabled := false

default transit_encryption_enabled := false

default authentication_required := false

has_replication_group if {
	count(replication_groups) > 0
}

_flag_true(r, key) if {
	some v in _attr(r, key)
	v == true
}

at_rest_encryption_enabled if {
	count(replication_groups) > 0
	count([r |
		some r in replication_groups
		not _flag_true(r, "at_rest_encryption_enabled")
	]) == 0
}

transit_encryption_enabled if {
	count(replication_groups) > 0
	count([r |
		some r in replication_groups
		not _flag_true(r, "transit_encryption_enabled")
	]) == 0
}

_authenticated(r) if {
	some v in _attr(r, "auth_token")
	v != null
	v != ""
}

_authenticated(r) if {
	some v in _attr(r, "auth_token_update_strategy")
	v != ""
}

_authenticated(r) if {
	some v in _attr(r, "transit_encryption_mode")
	lower(sprintf("%v", [v])) == "required"
	_flag_true(r, "transit_encryption_enabled")
}

authentication_required if {
	count(replication_groups) > 0
	count([r |
		some r in replication_groups
		not _authenticated(r)
	]) == 0
}

valid if {
	has_replication_group
	at_rest_encryption_enabled
	transit_encryption_enabled
	authentication_required
}

score := s if {
	points := [
		{"check": "has_replication_group", "weight": 20, "passed": has_replication_group},
		{"check": "at_rest_encryption_enabled", "weight": 30, "passed": at_rest_encryption_enabled},
		{"check": "transit_encryption_enabled", "weight": 30, "passed": transit_encryption_enabled},
		{"check": "authentication_required", "weight": 20, "passed": authentication_required},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_replication_group", "passed": has_replication_group, "severity": "high", "message": "At least one aws_elasticache_replication_group must be defined (HC.12)", "control": "HC.12"},
		{"check": "at_rest_encryption_enabled", "passed": at_rest_encryption_enabled, "severity": "high", "message": "Every replication group must set at_rest_encryption_enabled = true (HC.12)", "control": "HC.12"},
		{"check": "transit_encryption_enabled", "passed": transit_encryption_enabled, "severity": "high", "message": "Every replication group must set transit_encryption_enabled = true (HC.12)", "control": "HC.12"},
		{"check": "authentication_required", "passed": authentication_required, "severity": "high", "message": "Every replication group must require authentication through an auth_token or IAM authentication (HC.12)", "control": "HC.12"},
	]

	some c in all
	not c.passed
]
