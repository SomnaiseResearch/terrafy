package hc_24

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

_blocks(o, k) := [b |
	some b in _l(object.get(o, k, null))
	is_object(b)
]

_get(o, k) := _l(object.get(o, k, null))

minimum_password_length := 12

complexity_flags := [
	"require_uppercase",
	"require_lowercase",
	"require_numbers",
	"require_symbols",
]

user_pools := [r |
	some r in input.resource_changes
	r.type == "aws_cognito_user_pool"
]

default has_user_pool := false

default password_length_sufficient := false

default password_complexity_required := false

default mfa_enabled := false

has_user_pool if {
	count(user_pools) > 0
}

_length_ok(r) if {
	some policy in _blocks(_after(r), "password_policy")
	some v in _get(policy, "minimum_length")
	to_number(v) >= minimum_password_length
}

password_length_sufficient if {
	count(user_pools) > 0
	count([r |
		some r in user_pools
		not _length_ok(r)
	]) == 0
}

_complexity_ok(r) if {
	some policy in _blocks(_after(r), "password_policy")
	count([f |
		some f in complexity_flags
		some v in _get(policy, f)
		v == true
	]) == count(complexity_flags)
}

password_complexity_required if {
	count(user_pools) > 0
	count([r |
		some r in user_pools
		not _complexity_ok(r)
	]) == 0
}

_mfa_on(r) if {
	some v in _attr(r, "mfa_configuration")
	upper(sprintf("%v", [v])) in {"ON", "OPTIONAL"}
}

mfa_enabled if {
	count(user_pools) > 0
	count([r |
		some r in user_pools
		not _mfa_on(r)
	]) == 0
}

valid if {
	has_user_pool
	password_length_sufficient
	password_complexity_required
	mfa_enabled
}

score := s if {
	points := [
		{"check": "has_user_pool", "weight": 20, "passed": has_user_pool},
		{"check": "password_length_sufficient", "weight": 25, "passed": password_length_sufficient},
		{"check": "password_complexity_required", "weight": 25, "passed": password_complexity_required},
		{"check": "mfa_enabled", "weight": 30, "passed": mfa_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_user_pool", "passed": has_user_pool, "severity": "medium", "message": "At least one aws_cognito_user_pool must be defined (HC.24)", "control": "HC.24"},
		{"check": "password_length_sufficient", "passed": password_length_sufficient, "severity": "medium", "message": "Every user pool must declare password_policy.minimum_length of at least 12 (HC.24)", "control": "HC.24"},
		{"check": "password_complexity_required", "passed": password_complexity_required, "severity": "medium", "message": "Every user pool must require uppercase, lowercase, numbers and symbols (HC.24)", "control": "HC.24"},
		{"check": "mfa_enabled", "passed": mfa_enabled, "severity": "high", "message": "Every user pool must set mfa_configuration to \"ON\" or \"OPTIONAL\"; the default OFF disables MFA for every client (HC.24)", "control": "HC.24"},
	]

	some c in all
	not c.passed
]
