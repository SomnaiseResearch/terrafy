package hc_29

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

insecure_auth_flows := {
	"allow_user_password_auth",
	"allow_admin_user_password_auth",
	"user_password_auth",
	"admin_no_srp_auth",
}

clients := [r |
	some r in input.resource_changes
	r.type == "aws_cognito_user_pool_client"
]

default has_user_pool_client := false

default no_implicit_oauth_flow := false

default no_plaintext_password_flow := false

default user_existence_errors_prevented := false

has_user_pool_client if {
	count(clients) > 0
}

_uses_implicit(r) if {
	some flow in _attr(r, "allowed_oauth_flows")
	lower(sprintf("%v", [flow])) == "implicit"
}

no_implicit_oauth_flow if {
	count(clients) > 0
	count([r |
		some r in clients
		_uses_implicit(r)
	]) == 0
}

_uses_password_flow(r) if {
	some flow in _attr(r, "explicit_auth_flows")
	lower(sprintf("%v", [flow])) in insecure_auth_flows
}

no_plaintext_password_flow if {
	count(clients) > 0
	count([r |
		some r in clients
		_uses_password_flow(r)
	]) == 0
}

_existence_errors_prevented(r) if {
	some v in _attr(r, "prevent_user_existence_errors")
	upper(sprintf("%v", [v])) == "ENABLED"
}

user_existence_errors_prevented if {
	count(clients) > 0
	count([r |
		some r in clients
		not _existence_errors_prevented(r)
	]) == 0
}

valid if {
	has_user_pool_client
	no_implicit_oauth_flow
	no_plaintext_password_flow
	user_existence_errors_prevented
}

score := s if {
	points := [
		{"check": "has_user_pool_client", "weight": 20, "passed": has_user_pool_client},
		{"check": "no_implicit_oauth_flow", "weight": 30, "passed": no_implicit_oauth_flow},
		{"check": "no_plaintext_password_flow", "weight": 25, "passed": no_plaintext_password_flow},
		{"check": "user_existence_errors_prevented", "weight": 25, "passed": user_existence_errors_prevented},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_user_pool_client", "passed": has_user_pool_client, "severity": "medium", "message": "At least one aws_cognito_user_pool_client must be defined (HC.29)", "control": "HC.29"},
		{"check": "no_implicit_oauth_flow", "passed": no_implicit_oauth_flow, "severity": "medium", "message": "No app client may enable the implicit OAuth grant; it returns the token in the URL fragment (HC.29)", "control": "HC.29"},
		{"check": "no_plaintext_password_flow", "passed": no_plaintext_password_flow, "severity": "medium", "message": "No app client may permit ALLOW_USER_PASSWORD_AUTH or ALLOW_ADMIN_USER_PASSWORD_AUTH; use SRP instead (HC.29)", "control": "HC.29"},
		{"check": "user_existence_errors_prevented", "passed": user_existence_errors_prevented, "severity": "medium", "message": "Every app client must set prevent_user_existence_errors = \"ENABLED\" to stop account enumeration (HC.29)", "control": "HC.29"},
	]

	some c in all
	not c.passed
]
