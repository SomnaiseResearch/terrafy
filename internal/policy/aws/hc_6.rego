package hc_6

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

encryption_configs := [r |
	some r in input.resource_changes
	r.type == "aws_s3_bucket_server_side_encryption_configuration"
]

_defaults(r) := [d |
	some rule in _blocks(_after(r), "rule")
	some d in _blocks(rule, "apply_server_side_encryption_by_default")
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

encrypted_buckets := {b.name |
	some b in buckets
	some cfg in encryption_configs
	_targets(cfg, b)
}

default has_s3_bucket := false

default all_buckets_have_encryption := false

default encryption_uses_kms := false

default encryption_uses_customer_managed_key := false

has_s3_bucket if {
	count(buckets) > 0
}

all_buckets_have_encryption if {
	count(buckets) > 0
	count({b.name | some b in buckets} - encrypted_buckets) == 0
}

_uses_kms(r) if {
	some d in _defaults(r)
	some algo in _get(d, "sse_algorithm")
	lower(sprintf("%v", [algo])) == "aws:kms"
}

encryption_uses_kms if {
	count(encryption_configs) > 0
	count([r |
		some r in encryption_configs
		not _uses_kms(r)
	]) == 0
}

_names_key(r) if {
	some d in _defaults(r)
	some key in _get(d, "kms_master_key_id")
	key != null
	key != ""
}

encryption_uses_customer_managed_key if {
	count(encryption_configs) > 0
	count([r |
		some r in encryption_configs
		not _names_key(r)
	]) == 0
}

valid if {
	has_s3_bucket
	all_buckets_have_encryption
	encryption_uses_kms
	encryption_uses_customer_managed_key
}

score := s if {
	points := [
		{"check": "has_s3_bucket", "weight": 15, "passed": has_s3_bucket},
		{"check": "all_buckets_have_encryption", "weight": 40, "passed": all_buckets_have_encryption},
		{"check": "encryption_uses_kms", "weight": 25, "passed": encryption_uses_kms},
		{"check": "encryption_uses_customer_managed_key", "weight": 20, "passed": encryption_uses_customer_managed_key},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_s3_bucket", "passed": has_s3_bucket, "severity": "high", "message": "At least one aws_s3_bucket must be defined (HC.6)", "control": "HC.6"},
		{"check": "all_buckets_have_encryption", "passed": all_buckets_have_encryption, "severity": "high", "message": "Every aws_s3_bucket must be covered by an aws_s3_bucket_server_side_encryption_configuration (HC.6)", "control": "HC.6"},
		{"check": "encryption_uses_kms", "passed": encryption_uses_kms, "severity": "high", "message": "sse_algorithm must be \"aws:kms\"; the default SSE-S3 key carries no key policy or usage audit trail (HC.6)", "control": "HC.6"},
		{"check": "encryption_uses_customer_managed_key", "passed": encryption_uses_customer_managed_key, "severity": "medium", "message": "kms_master_key_id must name a customer managed key (HC.6)", "control": "HC.6"},
	]

	some c in all
	not c.passed
]
