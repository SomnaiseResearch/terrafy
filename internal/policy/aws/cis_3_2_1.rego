package cis_3_2_1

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

rds_clusters := [r |
	some r in input.resource_changes
	r.type == "aws_rds_cluster"
]

databases := array.concat(db_instances, rds_clusters)

default has_rds_database := false

default databases_encrypted_at_rest := false

has_rds_database if {
	count(databases) > 0
}

_encrypted(r) if {
	some v in _attr(r, "storage_encrypted")
	v == true
}

databases_encrypted_at_rest if {
	count(databases) > 0
	count([r |
		some r in databases
		not _encrypted(r)
	]) == 0
}

valid if {
	has_rds_database
	databases_encrypted_at_rest
}

score := s if {
	points := [
		{"check": "has_rds_database", "weight": 20, "passed": has_rds_database},
		{"check": "databases_encrypted_at_rest", "weight": 80, "passed": databases_encrypted_at_rest},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_rds_database", "passed": has_rds_database, "severity": "critical", "message": "At least one aws_db_instance or aws_rds_cluster must be defined (CIS 3.2.1)", "control": "3.2.1"},
		{"check": "databases_encrypted_at_rest", "passed": databases_encrypted_at_rest, "severity": "critical", "message": "Every RDS instance and Aurora cluster must set storage_encrypted = true (CIS 3.2.1)", "control": "3.2.1"},
	]

	some c in all
	not c.passed
]
