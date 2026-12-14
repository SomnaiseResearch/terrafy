package hc_13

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

all_databases := array.concat(db_instances, rds_clusters)

primary_databases := [r |
	some r in all_databases
	count(_attr(r, "replicate_source_db")) == 0
]

minimum_retention_days := 7

default has_database := false

default deletion_protection_enabled := false

default backup_retention_configured := false

default final_snapshot_retained := false

has_database if {
	count(all_databases) > 0
}

_flag_true(r, key) if {
	some v in _attr(r, key)
	v == true
}

deletion_protection_enabled if {
	count(all_databases) > 0
	count([r |
		some r in primary_databases
		not _flag_true(r, "deletion_protection")
	]) == 0
}

_retention_ok(r) if {
	some v in _attr(r, "backup_retention_period")
	to_number(v) >= minimum_retention_days
}

backup_retention_configured if {
	count(all_databases) > 0
	count([r |
		some r in primary_databases
		not _retention_ok(r)
	]) == 0
}

final_snapshot_retained if {
	count(all_databases) > 0
	count([r |
		some r in primary_databases
		_flag_true(r, "skip_final_snapshot")
	]) == 0
}

valid if {
	has_database
	deletion_protection_enabled
	backup_retention_configured
	final_snapshot_retained
}

score := s if {
	points := [
		{"check": "has_database", "weight": 15, "passed": has_database},
		{"check": "deletion_protection_enabled", "weight": 30, "passed": deletion_protection_enabled},
		{"check": "backup_retention_configured", "weight": 30, "passed": backup_retention_configured},
		{"check": "final_snapshot_retained", "weight": 25, "passed": final_snapshot_retained},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_database", "passed": has_database, "severity": "high", "message": "At least one aws_db_instance or aws_rds_cluster must be defined (HC.13)", "control": "HC.13"},
		{"check": "deletion_protection_enabled", "passed": deletion_protection_enabled, "severity": "high", "message": "Every database must set deletion_protection = true (HC.13)", "control": "HC.13"},
		{"check": "backup_retention_configured", "passed": backup_retention_configured, "severity": "high", "message": "Every database must set backup_retention_period to at least 7 days (HC.13)", "control": "HC.13"},
		{"check": "final_snapshot_retained", "passed": final_snapshot_retained, "severity": "high", "message": "No database may set skip_final_snapshot = true; the final snapshot is the last recoverable copy on destroy (HC.13)", "control": "HC.13"},
	]

	some c in all
	not c.passed
]
