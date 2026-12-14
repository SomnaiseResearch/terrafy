package cis_4_2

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

trails := [r |
	some r in input.resource_changes
	r.type == "aws_cloudtrail"
]

default has_cloudtrail := false

default log_file_validation_enabled := false

has_cloudtrail if {
	count(trails) > 0
}

_validation_on(r) if {
	some v in _attr(r, "enable_log_file_validation")
	v == true
}

log_file_validation_enabled if {
	count(trails) > 0
	count([r |
		some r in trails
		not _validation_on(r)
	]) == 0
}

valid if {
	has_cloudtrail
	log_file_validation_enabled
}

score := s if {
	points := [
		{"check": "has_cloudtrail", "weight": 25, "passed": has_cloudtrail},
		{"check": "log_file_validation_enabled", "weight": 75, "passed": log_file_validation_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_cloudtrail", "passed": has_cloudtrail, "severity": "high", "message": "An aws_cloudtrail resource must be defined (CIS 4.2)", "control": "4.2"},
		{"check": "log_file_validation_enabled", "passed": log_file_validation_enabled, "severity": "high", "message": "Every trail must set enable_log_file_validation = true (CIS 4.2)", "control": "4.2"},
	]

	some c in all
	not c.passed
]
