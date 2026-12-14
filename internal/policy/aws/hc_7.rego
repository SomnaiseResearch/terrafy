package hc_7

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

_blocks(o, k) := [b |
	some b in _l(object.get(o, k, null))
	is_object(b)
]

_get(o, k) := _l(object.get(o, k, null))

_refs(v, t) := {m[1] |
	some m in regex.find_all_string_submatch_n(
		sprintf(`%s\.([A-Za-z0-9_-]+)`, [t]),
		sprintf("%v", [v]),
		-1,
	)
}

buckets := [r |
	some r in input.resource_changes
	r.type == "aws_s3_bucket"
]

versioning_configs := [r |
	some r in input.resource_changes
	r.type == "aws_s3_bucket_versioning"
]

_targets(cfg, b) if {
	some n in _refs(object.get(_after(cfg), "bucket", ""), "aws_s3_bucket")
	n == b.name
}

_targets(cfg, b) if {
	v := object.get(_after(cfg), "bucket", null)
	is_string(v)
	not contains(v, "${")
	name := object.get(_after(b), "bucket", null)
	is_string(name)
	v == name
}

versioned_buckets := {b.name |
	some b in buckets
	some cfg in versioning_configs
	_targets(cfg, b)
}

default has_s3_bucket := false

default all_buckets_versioned := false

default versioning_status_enabled := false

has_s3_bucket if {
	count(buckets) > 0
}

all_buckets_versioned if {
	count(buckets) > 0
	count({b.name | some b in buckets} - versioned_buckets) == 0
}

_status_enabled(r) if {
	some cfg in _blocks(_after(r), "versioning_configuration")
	some status in _get(cfg, "status")
	lower(sprintf("%v", [status])) == "enabled"
}

versioning_status_enabled if {
	count(versioning_configs) > 0
	count([r |
		some r in versioning_configs
		not _status_enabled(r)
	]) == 0
}

valid if {
	has_s3_bucket
	all_buckets_versioned
	versioning_status_enabled
}

score := s if {
	points := [
		{"check": "has_s3_bucket", "weight": 20, "passed": has_s3_bucket},
		{"check": "all_buckets_versioned", "weight": 45, "passed": all_buckets_versioned},
		{"check": "versioning_status_enabled", "weight": 35, "passed": versioning_status_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_s3_bucket", "passed": has_s3_bucket, "severity": "medium", "message": "At least one aws_s3_bucket must be defined (HC.7)", "control": "HC.7"},
		{"check": "all_buckets_versioned", "passed": all_buckets_versioned, "severity": "medium", "message": "Every aws_s3_bucket must be covered by an aws_s3_bucket_versioning resource (HC.7)", "control": "HC.7"},
		{"check": "versioning_status_enabled", "passed": versioning_status_enabled, "severity": "medium", "message": "versioning_configuration.status must be \"Enabled\"; Suspended stops creating new object versions (HC.7)", "control": "HC.7"},
	]

	some c in all
	not c.passed
]
