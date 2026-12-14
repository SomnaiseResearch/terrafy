package cis_4_1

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

default multi_region_trail_exists := false

default global_service_events_included := false

default logging_enabled := false

has_cloudtrail if {
	count(trails) > 0
}

multi_region_trail_exists if {
	some r in trails
	some v in _attr(r, "is_multi_region_trail")
	v == true
}

_disables(r, key) if {
	some v in _attr(r, key)
	v == false
}

global_service_events_included if {
	count(trails) > 0
	count([r |
		some r in trails
		_disables(r, "include_global_service_events")
	]) == 0
}

logging_enabled if {
	count(trails) > 0
	count([r |
		some r in trails
		_disables(r, "enable_logging")
	]) == 0
}

valid if {
	has_cloudtrail
	multi_region_trail_exists
	global_service_events_included
	logging_enabled
}

score := s if {
	points := [
		{"check": "has_cloudtrail", "weight": 25, "passed": has_cloudtrail},
		{"check": "multi_region_trail_exists", "weight": 40, "passed": multi_region_trail_exists},
		{"check": "global_service_events_included", "weight": 20, "passed": global_service_events_included},
		{"check": "logging_enabled", "weight": 15, "passed": logging_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_cloudtrail", "passed": has_cloudtrail, "severity": "critical", "message": "An aws_cloudtrail resource must be defined (CIS 4.1)", "control": "4.1"},
		{"check": "multi_region_trail_exists", "passed": multi_region_trail_exists, "severity": "critical", "message": "At least one trail must set is_multi_region_trail = true so activity in unused regions is captured (CIS 4.1)", "control": "4.1"},
		{"check": "global_service_events_included", "passed": global_service_events_included, "severity": "high", "message": "include_global_service_events must not be disabled; IAM and other global service events would be lost (CIS 4.1)", "control": "4.1"},
		{"check": "logging_enabled", "passed": logging_enabled, "severity": "critical", "message": "enable_logging must not be disabled; the trail would record nothing (CIS 4.1)", "control": "4.1"},
	]

	some c in all
	not c.passed
]
