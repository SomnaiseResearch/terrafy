package cis_3_1_4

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

bucket_blocks := [r |
	some r in input.resource_changes
	r.type == "aws_s3_bucket_public_access_block"
]

account_blocks := [r |
	some r in input.resource_changes
	r.type == "aws_s3_account_public_access_block"
]

all_blocks := array.concat(bucket_blocks, account_blocks)

default has_public_access_block := false

default public_access_blocks_fully_enabled := false

default all_buckets_block_public_access := false

has_public_access_block if {
	count(all_blocks) > 0
}

_settings := [
	"block_public_acls",
	"block_public_policy",
	"ignore_public_acls",
	"restrict_public_buckets",
]

_block_ok(r) if {
	count([s |
		some s in _settings
		object.get(_after(r), s, false) == true
	]) == 4
}

public_access_blocks_fully_enabled if {
	count(all_blocks) > 0
	count([r |
		some r in all_blocks
		not _block_ok(r)
	]) == 0
}

_protected_buckets := {b.name |
	some b in buckets
	some pab in bucket_blocks
	_block_ok(pab)
	_targets(pab, b)
}

_targets(pab, b) if {
	some n in _refs(object.get(_after(pab), "bucket", ""), "aws_s3_bucket")
	n == b.name
}

_targets(pab, b) if {
	v := object.get(_after(pab), "bucket", null)
	is_string(v)
	not contains(v, "${")
	v == object.get(_after(b), "bucket", " ")
}

all_buckets_block_public_access if {
	count(buckets) > 0
	count({b.name | some b in buckets} - _protected_buckets) == 0
}

all_buckets_block_public_access if {
	count(buckets) > 0
	some r in account_blocks
	_block_ok(r)
}

valid if {
	has_public_access_block
	public_access_blocks_fully_enabled
	all_buckets_block_public_access
}

score := s if {
	points := [
		{"check": "has_public_access_block", "weight": 20, "passed": has_public_access_block},
		{"check": "public_access_blocks_fully_enabled", "weight": 40, "passed": public_access_blocks_fully_enabled},
		{"check": "all_buckets_block_public_access", "weight": 40, "passed": all_buckets_block_public_access},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_public_access_block", "passed": has_public_access_block, "severity": "critical", "message": "An aws_s3_bucket_public_access_block resource must be defined (CIS 3.1.4)", "control": "3.1.4"},
		{"check": "public_access_blocks_fully_enabled", "passed": public_access_blocks_fully_enabled, "severity": "critical", "message": "block_public_acls, block_public_policy, ignore_public_acls and restrict_public_buckets must all be true (CIS 3.1.4)", "control": "3.1.4"},
		{"check": "all_buckets_block_public_access", "passed": all_buckets_block_public_access, "severity": "critical", "message": "Every aws_s3_bucket must be covered by a fully enabled public access block (CIS 3.1.4)", "control": "3.1.4"},
	]

	some c in all
	not c.passed
]
