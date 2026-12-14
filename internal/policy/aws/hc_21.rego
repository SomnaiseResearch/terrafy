package hc_21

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

all_methods := [r |
	some r in input.resource_changes
	r.type == "aws_api_gateway_method"
]

_is_preflight(r) if {
	some v in _attr(r, "http_method")
	upper(sprintf("%v", [v])) == "OPTIONS"
}

methods := [r |
	some r in all_methods
	not _is_preflight(r)
]

stages := [r |
	some r in input.resource_changes
	r.type in {"aws_api_gateway_stage", "aws_apigatewayv2_stage"}
]

method_settings := [r |
	some r in input.resource_changes
	r.type == "aws_api_gateway_method_settings"
]

default has_api_gateway := false

default methods_require_authorization := false

default stage_throttling_configured := false

default response_cache_encrypted := false

has_api_gateway if {
	count(all_methods) + count(stages) > 0
}

_authorized(r) if {
	some v in _attr(r, "authorization")
	upper(sprintf("%v", [v])) != "NONE"
}

_authorized(r) if {
	some v in _attr(r, "api_key_required")
	v == true
}

_authorized(r) if {
	some v in _attr(r, "authorizer_id")
	v != ""
}

methods_require_authorization if {
	has_api_gateway
	count([r |
		some r in methods
		not _authorized(r)
	]) == 0
}

_throttled(r) if {
	some cfg in _blocks(_after(r), "settings")
	some key in ["throttling_rate_limit", "throttling_burst_limit"]
	some v in _get(cfg, key)
	to_number(v) > 0
}

stage_throttling_configured if {
	has_api_gateway
	count(method_settings) > 0
	count([r |
		some r in method_settings
		not _throttled(r)
	]) == 0
}

_cache_enabled_but_plain(r) if {
	some cfg in _blocks(_after(r), "settings")
	some enabled in _get(cfg, "caching_enabled")
	enabled == true
	not _cache_encrypted(cfg)
}

_cache_encrypted(cfg) if {
	some v in _get(cfg, "cache_data_encrypted")
	v == true
}

response_cache_encrypted if {
	has_api_gateway
	count([r |
		some r in method_settings
		_cache_enabled_but_plain(r)
	]) == 0
}

valid if {
	has_api_gateway
	methods_require_authorization
	stage_throttling_configured
	response_cache_encrypted
}

score := s if {
	points := [
		{"check": "has_api_gateway", "weight": 20, "passed": has_api_gateway},
		{"check": "methods_require_authorization", "weight": 45, "passed": methods_require_authorization},
		{"check": "stage_throttling_configured", "weight": 20, "passed": stage_throttling_configured},
		{"check": "response_cache_encrypted", "weight": 15, "passed": response_cache_encrypted},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_api_gateway", "passed": has_api_gateway, "severity": "high", "message": "At least one API Gateway method or stage must be defined (HC.21)", "control": "HC.21"},
		{"check": "methods_require_authorization", "passed": methods_require_authorization, "severity": "high", "message": "Every API Gateway method except OPTIONS must set an authorization type other than NONE or require an API key (HC.21)", "control": "HC.21"},
		{"check": "stage_throttling_configured", "passed": stage_throttling_configured, "severity": "medium", "message": "An aws_api_gateway_method_settings resource must declare throttling_rate_limit or throttling_burst_limit (HC.21)", "control": "HC.21"},
		{"check": "response_cache_encrypted", "passed": response_cache_encrypted, "severity": "medium", "message": "A stage with caching_enabled must also set cache_data_encrypted = true (HC.21)", "control": "HC.21"},
	]

	some c in all
	not c.passed
]
