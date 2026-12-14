package hc_1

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

_credential_names := {
	"password",
	"master_password",
	"master_user_password",
	"secret_string",
	"auth_token",
	"private_key",
	"certificate_private_key",
	"access_key",
	"secret_key",
	"secret_access_key",
	"api_key",
	"client_secret",
	"token",
}

_credential_fragments := {
	"_password",
	"password_",
	"_secret_key",
	"_private_key",
	"_api_key",
	"_auth_token",
}

_is_credential_name(key) if {
	lower(key) in _credential_names
}

_is_credential_name(key) if {
	some fragment in _credential_fragments
	contains(lower(key), fragment)
}

_is_literal_secret(v) if {
	is_string(v)
	not contains(v, "${")
	not startswith(v, "arn:")
	not startswith(lower(v), "alias/")
	count(v) >= 6
}

hardcoded_credentials := [entry |
	some r in input.resource_changes
	walk(_after(r), [path, value])
	count(path) > 0
	key := path[count(path) - 1]
	is_string(key)
	_is_credential_name(key)
	_is_literal_secret(value)
	entry := {"address": r.address, "attribute": key}
]

access_key_literals := [r.address |
	some r in input.resource_changes
	walk(_after(r), [_, value])
	is_string(value)
	regex.match(`(AKIA|ASIA)[0-9A-Z]{16}`, value)
]

default no_hardcoded_credential_values := false

default no_aws_access_key_literals := false

no_hardcoded_credential_values if {
	count(hardcoded_credentials) == 0
}

no_aws_access_key_literals if {
	count(access_key_literals) == 0
}

valid if {
	no_hardcoded_credential_values
	no_aws_access_key_literals
}

score := s if {
	points := [
		{"check": "no_hardcoded_credential_values", "weight": 60, "passed": no_hardcoded_credential_values},
		{"check": "no_aws_access_key_literals", "weight": 40, "passed": no_aws_access_key_literals},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "no_hardcoded_credential_values", "passed": no_hardcoded_credential_values, "severity": "critical", "message": "A credential is written as a literal string; use a variable, random_password or a Secrets Manager reference instead (HC.1)", "control": "HC.1"},
		{"check": "no_aws_access_key_literals", "passed": no_aws_access_key_literals, "severity": "critical", "message": "An AWS access key identifier appears in the configuration; use an IAM role instead of long-lived keys (HC.1)", "control": "HC.1"},
	]

	some c in all
	not c.passed
]
