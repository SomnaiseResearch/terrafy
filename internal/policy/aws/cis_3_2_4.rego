package cis_3_2_4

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

db_instances := [r |
	some r in input.resource_changes
	r.type == "aws_db_instance"
]

primary_instances := [r |
	some r in db_instances
	count(_attr(r, "replicate_source_db")) == 0
]

default has_db_instance := false

default multi_az_enabled := false

has_db_instance if {
	count(db_instances) > 0
}

_multi_az(r) if {
	some v in _attr(r, "multi_az")
	v == true
}

multi_az_enabled if {
	count(db_instances) > 0
	count([r |
		some r in primary_instances
		not _multi_az(r)
	]) == 0
}

valid if {
	has_db_instance
	multi_az_enabled
}

score := s if {
	points := [
		{"check": "has_db_instance", "weight": 20, "passed": has_db_instance},
		{"check": "multi_az_enabled", "weight": 80, "passed": multi_az_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_db_instance", "passed": has_db_instance, "severity": "medium", "message": "At least one aws_db_instance must be defined (CIS 3.2.4)", "control": "3.2.4"},
		{"check": "multi_az_enabled", "passed": multi_az_enabled, "severity": "medium", "message": "Every primary aws_db_instance must set multi_az = true for automatic failover to a second Availability Zone (CIS 3.2.4)", "control": "3.2.4"},
	]

	some c in all
	not c.passed
]
