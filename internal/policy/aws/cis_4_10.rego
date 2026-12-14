package cis_4_10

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

_nonempty(o, k) if {
	some v in _l(object.get(o, k, null))
	v != null
	v != ""
}

distributions := [r |
	some r in input.resource_changes
	r.type == "aws_cloudfront_distribution"
]

load_balancers := [r |
	some r in input.resource_changes
	r.type in {"aws_lb", "aws_alb"}
	not _is_gateway_lb(r)
]

_is_gateway_lb(r) if {
	some v in _attr(r, "load_balancer_type")
	lower(sprintf("%v", [v])) == "gateway"
}

api_stages := [r |
	some r in input.resource_changes
	r.type in {"aws_api_gateway_stage", "aws_apigatewayv2_stage"}
]

frontends := array.concat(array.concat(distributions, load_balancers), api_stages)

default has_web_frontend := false

default cloudfront_access_logging_enabled := false

default load_balancer_access_logging_enabled := false

default api_gateway_access_logging_enabled := false

has_web_frontend if {
	count(frontends) > 0
}

_cloudfront_ok(r) if {
	some cfg in _blocks(_after(r), "logging_config")
	_nonempty(cfg, "bucket")
}

cloudfront_access_logging_enabled if {
	has_web_frontend
	count([r | some r in distributions; not _cloudfront_ok(r)]) == 0
}

_lb_ok(r) if {
	some cfg in _blocks(_after(r), "access_logs")
	_nonempty(cfg, "bucket")
	some enabled in _l(object.get(cfg, "enabled", null))
	enabled == true
}

load_balancer_access_logging_enabled if {
	has_web_frontend
	count([r | some r in load_balancers; not _lb_ok(r)]) == 0
}

_stage_ok(r) if {
	some cfg in _blocks(_after(r), "access_log_settings")
	_nonempty(cfg, "destination_arn")
}

api_gateway_access_logging_enabled if {
	has_web_frontend
	count([r | some r in api_stages; not _stage_ok(r)]) == 0
}

valid if {
	has_web_frontend
	cloudfront_access_logging_enabled
	load_balancer_access_logging_enabled
	api_gateway_access_logging_enabled
}

score := s if {
	points := [
		{"check": "has_web_frontend", "weight": 20, "passed": has_web_frontend},
		{"check": "cloudfront_access_logging_enabled", "weight": 27, "passed": cloudfront_access_logging_enabled},
		{"check": "load_balancer_access_logging_enabled", "weight": 27, "passed": load_balancer_access_logging_enabled},
		{"check": "api_gateway_access_logging_enabled", "weight": 26, "passed": api_gateway_access_logging_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_web_frontend", "passed": has_web_frontend, "severity": "medium", "message": "At least one CloudFront distribution, load balancer or API Gateway stage must be defined (CIS 4.10)", "control": "4.10"},
		{"check": "cloudfront_access_logging_enabled", "passed": cloudfront_access_logging_enabled, "severity": "medium", "message": "Every CloudFront distribution must declare a logging_config with a destination bucket (CIS 4.10)", "control": "4.10"},
		{"check": "load_balancer_access_logging_enabled", "passed": load_balancer_access_logging_enabled, "severity": "medium", "message": "Every load balancer must set access_logs with enabled = true and a bucket (CIS 4.10)", "control": "4.10"},
		{"check": "api_gateway_access_logging_enabled", "passed": api_gateway_access_logging_enabled, "severity": "medium", "message": "Every API Gateway stage must set access_log_settings with a destination_arn (CIS 4.10)", "control": "4.10"},
	]

	some c in all
	not c.passed
]
