package cis_5_16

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

hub_accounts := [r |
	some r in input.resource_changes
	r.type == "aws_securityhub_account"
]

standards_subscriptions := [r |
	some r in input.resource_changes
	r.type == "aws_securityhub_standards_subscription"
]

default has_security_hub_account := false

default security_standards_enabled := false

has_security_hub_account if {
	count(hub_accounts) > 0
}

_default_standards_off(r) if {
	some v in _attr(r, "enable_default_standards")
	v == false
}

security_standards_enabled if {
	count(hub_accounts) > 0
	count([r |
		some r in hub_accounts
		_default_standards_off(r)
	]) == 0
}

security_standards_enabled if {
	count(hub_accounts) > 0
	count(standards_subscriptions) > 0
}

valid if {
	has_security_hub_account
	security_standards_enabled
}

score := s if {
	points := [
		{"check": "has_security_hub_account", "weight": 60, "passed": has_security_hub_account},
		{"check": "security_standards_enabled", "weight": 40, "passed": security_standards_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_security_hub_account", "passed": has_security_hub_account, "severity": "medium", "message": "An aws_securityhub_account resource must be defined to enable Security Hub (CIS 5.16)", "control": "5.16"},
		{"check": "security_standards_enabled", "passed": security_standards_enabled, "severity": "medium", "message": "Security Hub must run at least one standard: keep enable_default_standards on or declare aws_securityhub_standards_subscription resources (CIS 5.16)", "control": "5.16"},
	]

	some c in all
	not c.passed
]
