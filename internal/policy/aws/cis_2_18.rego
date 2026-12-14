package cis_2_18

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

analyzers := [r |
	some r in input.resource_changes
	r.type == "aws_accessanalyzer_analyzer"
]

default has_access_analyzer := false

default analyzer_detects_external_access := false

has_access_analyzer if {
	count(analyzers) > 0
}

_external_type(r) if {
	some v in _attr(r, "type")
	upper(sprintf("%v", [v])) in {"ACCOUNT", "ORGANIZATION"}
}

_external_type(r) if {
	count(_attr(r, "type")) == 0
}

analyzer_detects_external_access if {
	some r in analyzers
	_external_type(r)
}

valid if {
	has_access_analyzer
	analyzer_detects_external_access
}

score := s if {
	points := [
		{"check": "has_access_analyzer", "weight": 60, "passed": has_access_analyzer},
		{"check": "analyzer_detects_external_access", "weight": 40, "passed": analyzer_detects_external_access},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_access_analyzer", "passed": has_access_analyzer, "severity": "medium", "message": "An aws_accessanalyzer_analyzer resource must be defined (CIS 2.18)", "control": "2.18"},
		{"check": "analyzer_detects_external_access", "passed": analyzer_detects_external_access, "severity": "medium", "message": "An analyzer of type ACCOUNT or ORGANIZATION is required to report external access findings (CIS 2.18)", "control": "2.18"},
	]

	some c in all
	not c.passed
]
