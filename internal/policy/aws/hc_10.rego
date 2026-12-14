package hc_10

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

_blocks(o, k) := [b |
	some b in _l(object.get(o, k, null))
	is_object(b)
]

_get(o, k) := _l(object.get(o, k, null))

clusters := [r |
	some r in input.resource_changes
	r.type == "aws_redshift_cluster"
]

logging_resources := [r |
	some r in input.resource_changes
	r.type == "aws_redshift_logging"
]

default has_redshift_cluster := false

default clusters_encrypted := false

default clusters_not_publicly_accessible := false

default enhanced_vpc_routing_enabled := false

default audit_logging_enabled := false

has_redshift_cluster if {
	count(clusters) > 0
}

_flag_true(r, key) if {
	some v in _attr(r, key)
	v == true
}

clusters_encrypted if {
	count(clusters) > 0
	count([r |
		some r in clusters
		not _flag_true(r, "encrypted")
	]) == 0
}

clusters_not_publicly_accessible if {
	count(clusters) > 0
	count([r |
		some r in clusters
		_flag_true(r, "publicly_accessible")
	]) == 0
}

enhanced_vpc_routing_enabled if {
	count(clusters) > 0
	count([r |
		some r in clusters
		not _flag_true(r, "enhanced_vpc_routing")
	]) == 0
}

_cluster_logging(r) if {
	some b in _blocks(_after(r), "logging")
	some v in _get(b, "enable")
	v == true
}

_cluster_logging(r) if {
	some b in _blocks(_after(r), "logging")
	some v in _get(b, "bucket_name")
	v != ""
}

audit_logging_enabled if {
	count(clusters) > 0
	count([r |
		some r in clusters
		not _cluster_logging(r)
	]) == 0
}

audit_logging_enabled if {
	count(clusters) > 0
	count(logging_resources) > 0
}

valid if {
	has_redshift_cluster
	clusters_encrypted
	clusters_not_publicly_accessible
	enhanced_vpc_routing_enabled
	audit_logging_enabled
}

score := s if {
	points := [
		{"check": "has_redshift_cluster", "weight": 15, "passed": has_redshift_cluster},
		{"check": "clusters_encrypted", "weight": 30, "passed": clusters_encrypted},
		{"check": "clusters_not_publicly_accessible", "weight": 30, "passed": clusters_not_publicly_accessible},
		{"check": "enhanced_vpc_routing_enabled", "weight": 10, "passed": enhanced_vpc_routing_enabled},
		{"check": "audit_logging_enabled", "weight": 15, "passed": audit_logging_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_redshift_cluster", "passed": has_redshift_cluster, "severity": "high", "message": "At least one aws_redshift_cluster must be defined (HC.10)", "control": "HC.10"},
		{"check": "clusters_encrypted", "passed": clusters_encrypted, "severity": "high", "message": "Every Redshift cluster must set encrypted = true (HC.10)", "control": "HC.10"},
		{"check": "clusters_not_publicly_accessible", "passed": clusters_not_publicly_accessible, "severity": "critical", "message": "No Redshift cluster may set publicly_accessible = true (HC.10)", "control": "HC.10"},
		{"check": "enhanced_vpc_routing_enabled", "passed": enhanced_vpc_routing_enabled, "severity": "medium", "message": "Every Redshift cluster must set enhanced_vpc_routing = true so COPY and UNLOAD traffic stays inside the VPC (HC.10)", "control": "HC.10"},
		{"check": "audit_logging_enabled", "passed": audit_logging_enabled, "severity": "medium", "message": "Redshift audit logging must be configured through a logging block or an aws_redshift_logging resource (HC.10)", "control": "HC.10"},
	]

	some c in all
	not c.passed
]
