package cis_3_2_2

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

cluster_instances := [r |
	some r in input.resource_changes
	r.type == "aws_rds_cluster_instance"
]

instances := array.concat(db_instances, cluster_instances)

default has_rds_instance := false

default auto_minor_version_upgrade_enabled := false

has_rds_instance if {
	count(instances) > 0
}

_upgrade_disabled(r) if {
	some v in _attr(r, "auto_minor_version_upgrade")
	v == false
}

auto_minor_version_upgrade_enabled if {
	count(instances) > 0
	count([r |
		some r in instances
		_upgrade_disabled(r)
	]) == 0
}

valid if {
	has_rds_instance
	auto_minor_version_upgrade_enabled
}

score := s if {
	points := [
		{"check": "has_rds_instance", "weight": 20, "passed": has_rds_instance},
		{"check": "auto_minor_version_upgrade_enabled", "weight": 80, "passed": auto_minor_version_upgrade_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_rds_instance", "passed": has_rds_instance, "severity": "medium", "message": "At least one aws_db_instance or aws_rds_cluster_instance must be defined (CIS 3.2.2)", "control": "3.2.2"},
		{"check": "auto_minor_version_upgrade_enabled", "passed": auto_minor_version_upgrade_enabled, "severity": "medium", "message": "auto_minor_version_upgrade must not be disabled; minor engine security patches would no longer be applied (CIS 3.2.2)", "control": "3.2.2"},
	]

	some c in all
	not c.passed
]
