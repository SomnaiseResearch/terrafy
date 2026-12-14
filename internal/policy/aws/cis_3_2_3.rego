package cis_3_2_3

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

default not_publicly_accessible := false

has_rds_instance if {
	count(instances) > 0
}

_public(r) if {
	some v in _attr(r, "publicly_accessible")
	v == true
}

not_publicly_accessible if {
	count(instances) > 0
	count([r |
		some r in instances
		_public(r)
	]) == 0
}

valid if {
	has_rds_instance
	not_publicly_accessible
}

score := s if {
	points := [
		{"check": "has_rds_instance", "weight": 20, "passed": has_rds_instance},
		{"check": "not_publicly_accessible", "weight": 80, "passed": not_publicly_accessible},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_rds_instance", "passed": has_rds_instance, "severity": "critical", "message": "At least one aws_db_instance or aws_rds_cluster_instance must be defined (CIS 3.2.3)", "control": "3.2.3"},
		{"check": "not_publicly_accessible", "passed": not_publicly_accessible, "severity": "critical", "message": "No RDS instance may set publicly_accessible = true; databases must not be reachable from the Internet (CIS 3.2.3)", "control": "3.2.3"},
	]

	some c in all
	not c.passed
]
