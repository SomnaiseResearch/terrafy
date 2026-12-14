package cis_4_4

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

trails := [r |
	some r in input.resource_changes
	r.type == "aws_cloudtrail"
]

bucket_loggings := [r |
	some r in input.resource_changes
	r.type == "aws_s3_bucket_logging"
]

trail_buckets := {n |
	some t in trails
	some n in _refs(object.get(_after(t), "s3_bucket_name", ""), "aws_s3_bucket")
}

logged_buckets := {n |
	some lg in bucket_loggings
	some n in _refs(object.get(_after(lg), "bucket", ""), "aws_s3_bucket")
}

log_target_buckets := {n |
	some lg in bucket_loggings
	some n in _refs(object.get(_after(lg), "target_bucket", ""), "aws_s3_bucket")
}

default has_cloudtrail := false

default has_bucket_logging := false

default cloudtrail_bucket_has_access_logging := false

default access_logs_target_separate_bucket := false

has_cloudtrail if {
	count(trails) > 0
}

has_bucket_logging if {
	count(bucket_loggings) > 0
}

cloudtrail_bucket_has_access_logging if {
	count(trail_buckets) > 0
	count(trail_buckets - logged_buckets) == 0
}

access_logs_target_separate_bucket if {
	count(trail_buckets) > 0
	count(bucket_loggings) > 0
	count(trail_buckets & log_target_buckets) == 0
}

valid if {
	has_cloudtrail
	has_bucket_logging
	cloudtrail_bucket_has_access_logging
	access_logs_target_separate_bucket
}

score := s if {
	points := [
		{"check": "has_cloudtrail", "weight": 20, "passed": has_cloudtrail},
		{"check": "has_bucket_logging", "weight": 25, "passed": has_bucket_logging},
		{"check": "cloudtrail_bucket_has_access_logging", "weight": 40, "passed": cloudtrail_bucket_has_access_logging},
		{"check": "access_logs_target_separate_bucket", "weight": 15, "passed": access_logs_target_separate_bucket},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_cloudtrail", "passed": has_cloudtrail, "severity": "medium", "message": "An aws_cloudtrail resource must be defined (CIS 4.4)", "control": "4.4"},
		{"check": "has_bucket_logging", "passed": has_bucket_logging, "severity": "medium", "message": "An aws_s3_bucket_logging resource must be defined (CIS 4.4)", "control": "4.4"},
		{"check": "cloudtrail_bucket_has_access_logging", "passed": cloudtrail_bucket_has_access_logging, "severity": "medium", "message": "The S3 bucket referenced by aws_cloudtrail.s3_bucket_name must have server access logging enabled (CIS 4.4)", "control": "4.4"},
		{"check": "access_logs_target_separate_bucket", "passed": access_logs_target_separate_bucket, "severity": "low", "message": "Server access logs must be delivered to a bucket other than the CloudTrail bucket itself (CIS 4.4)", "control": "4.4"},
	]

	some c in all
	not c.passed
]
