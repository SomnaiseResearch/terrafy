package cis_3_1_1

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

_doc(s) := d if {
	startswith(s, "${jsonencode(")
	endswith(s, ")}")
	d := json.unmarshal(substring(s, 13, count(s) - 15))
}

_doc(s) := d if {
	not startswith(s, "${")
	d := json.unmarshal(s)
}

_field(o, name) := v if {
	v := object.get(o, name, null)
	v != null
}

_field(o, name) := v if {
	object.get(o, name, null) == null
	v := object.get(o, lower(name), null)
	v != null
}

_statements(s) := [st |
	some st in _l(_field(_doc(s), "Statement"))
	is_object(st)
]

buckets := [r |
	some r in input.resource_changes
	r.type == "aws_s3_bucket"
]

bucket_policies := [r |
	some r in input.resource_changes
	r.type == "aws_s3_bucket_policy"
]

default has_bucket_policy := false

default policies_deny_insecure_transport := false

default all_buckets_deny_http := false

has_bucket_policy if {
	count(bucket_policies) > 0
}

_denies_insecure_transport(doc) if {
	some st in _statements(doc)
	lower(sprintf("%v", [_field(st, "Effect")])) == "deny"
	cond := _field(st, "Condition")
	bools := _field(cond, "Bool")
	some key, raw in bools
	lower(key) == "aws:securetransport"
	some v in _l(raw)
	lower(sprintf("%v", [v])) == "false"
}

_policy_ok(r) if {
	_denies_insecure_transport(sprintf("%v", [object.get(_after(r), "policy", "")]))
}

policies_deny_insecure_transport if {
	count(bucket_policies) > 0
	count([r |
		some r in bucket_policies
		not _policy_ok(r)
	]) == 0
}

_protected_buckets := {b.name |
	some b in buckets
	some p in bucket_policies
	_policy_ok(p)
	_targets(p, b)
}

_targets(p, b) if {
	some n in _refs(object.get(_after(p), "bucket", ""), "aws_s3_bucket")
	n == b.name
}

_targets(p, b) if {
	v := object.get(_after(p), "bucket", null)
	is_string(v)
	not contains(v, "${")
	name := object.get(_after(b), "bucket", null)
	is_string(name)
	v == name
}

all_buckets_deny_http if {
	count(buckets) > 0
	count({b.name | some b in buckets} - _protected_buckets) == 0
}

valid if {
	has_bucket_policy
	policies_deny_insecure_transport
	all_buckets_deny_http
}

score := s if {
	points := [
		{"check": "has_bucket_policy", "weight": 20, "passed": has_bucket_policy},
		{"check": "policies_deny_insecure_transport", "weight": 40, "passed": policies_deny_insecure_transport},
		{"check": "all_buckets_deny_http", "weight": 40, "passed": all_buckets_deny_http},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_bucket_policy", "passed": has_bucket_policy, "severity": "high", "message": "An aws_s3_bucket_policy resource must be defined (CIS 3.1.1)", "control": "3.1.1"},
		{"check": "policies_deny_insecure_transport", "passed": policies_deny_insecure_transport, "severity": "high", "message": "Every bucket policy must contain a Deny statement with Condition Bool aws:SecureTransport = false (CIS 3.1.1)", "control": "3.1.1"},
		{"check": "all_buckets_deny_http", "passed": all_buckets_deny_http, "severity": "high", "message": "Every aws_s3_bucket must be covered by a bucket policy that denies HTTP requests (CIS 3.1.1)", "control": "3.1.1"},
	]

	some c in all
	not c.passed
]
