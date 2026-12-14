package hc_15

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

function_urls := [r |
	some r in input.resource_changes
	r.type == "aws_lambda_function_url"
]

default function_urls_require_iam := false

default function_url_cors_restricted := false

_iam_authorized(r) if {
	some v in _attr(r, "authorization_type")
	upper(sprintf("%v", [v])) == "AWS_IAM"
}

function_urls_require_iam if {
	count([r |
		some r in function_urls
		not _iam_authorized(r)
	]) == 0
}

_wildcard_cors(r) if {
	some cors in _blocks(_after(r), "cors")
	some origin in _get(cors, "allow_origins")
	sprintf("%v", [origin]) == "*"
}

function_url_cors_restricted if {
	count([r |
		some r in function_urls
		_wildcard_cors(r)
	]) == 0
}

valid if {
	function_urls_require_iam
	function_url_cors_restricted
}

score := s if {
	points := [
		{"check": "function_urls_require_iam", "weight": 65, "passed": function_urls_require_iam},
		{"check": "function_url_cors_restricted", "weight": 35, "passed": function_url_cors_restricted},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "function_urls_require_iam", "passed": function_urls_require_iam, "severity": "high", "message": "Every aws_lambda_function_url must set authorization_type = \"AWS_IAM\"; NONE exposes the function to the whole internet (HC.15)", "control": "HC.15"},
		{"check": "function_url_cors_restricted", "passed": function_url_cors_restricted, "severity": "medium", "message": "A Lambda function URL allows \"*\" as a CORS origin; name the specific origins instead (HC.15)", "control": "HC.15"},
	]

	some c in all
	not c.passed
]
