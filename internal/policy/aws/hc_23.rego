package hc_23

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

minimum_recovery_days := 7

secrets := [r |
	some r in input.resource_changes
	r.type == "aws_secretsmanager_secret"
]

rotations := [r |
	some r in input.resource_changes
	r.type == "aws_secretsmanager_secret_rotation"
]

default has_secret := false

default secrets_use_customer_managed_key := false

default rotation_configured := false

default recovery_window_retained := false

has_secret if {
	count(secrets) > 0
}

_kms_set(r) if {
	some v in _attr(r, "kms_key_id")
	v != null
	v != ""
}

secrets_use_customer_managed_key if {
	count(secrets) > 0
	count([r |
		some r in secrets
		not _kms_set(r)
	]) == 0
}

rotation_configured if {
	count(secrets) > 0
	count(rotations) > 0
}

rotation_configured if {
	count(secrets) > 0
	count([r |
		some r in secrets
		count(_attr(r, "rotation_rules")) > 0
	]) == count(secrets)
}

_short_recovery(r) if {
	some v in _attr(r, "recovery_window_in_days")
	to_number(v) < minimum_recovery_days
}

recovery_window_retained if {
	count(secrets) > 0
	count([r |
		some r in secrets
		_short_recovery(r)
	]) == 0
}

valid if {
	has_secret
	secrets_use_customer_managed_key
	rotation_configured
	recovery_window_retained
}

score := s if {
	points := [
		{"check": "has_secret", "weight": 20, "passed": has_secret},
		{"check": "secrets_use_customer_managed_key", "weight": 35, "passed": secrets_use_customer_managed_key},
		{"check": "rotation_configured", "weight": 30, "passed": rotation_configured},
		{"check": "recovery_window_retained", "weight": 15, "passed": recovery_window_retained},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_secret", "passed": has_secret, "severity": "medium", "message": "At least one aws_secretsmanager_secret must be defined (HC.23)", "control": "HC.23"},
		{"check": "secrets_use_customer_managed_key", "passed": secrets_use_customer_managed_key, "severity": "medium", "message": "Every secret must set kms_key_id; the AWS-managed aws/secretsmanager key carries no restrictive key policy (HC.23)", "control": "HC.23"},
		{"check": "rotation_configured", "passed": rotation_configured, "severity": "medium", "message": "An aws_secretsmanager_secret_rotation resource must schedule rotation; an unrotated secret has an unbounded exposure window (HC.23)", "control": "HC.23"},
		{"check": "recovery_window_retained", "passed": recovery_window_retained, "severity": "low", "message": "recovery_window_in_days must be at least 7; a shorter window makes deletion irreversible (HC.23)", "control": "HC.23"},
	]

	some c in all
	not c.passed
]
