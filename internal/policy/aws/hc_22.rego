package hc_22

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

_refs(v, t) := {m[1] |
	some m in regex.find_all_string_submatch_n(
		sprintf(`%s\.([A-Za-z0-9_-]+)`, [t]),
		sprintf("%v", [v]),
		-1,
	)
}

web_acls := [r |
	some r in input.resource_changes
	r.type == "aws_wafv2_web_acl"
]

associations := [r |
	some r in input.resource_changes
	r.type == "aws_wafv2_web_acl_association"
]

logging_configs := [r |
	some r in input.resource_changes
	r.type == "aws_wafv2_web_acl_logging_configuration"
]

distributions := [r |
	some r in input.resource_changes
	r.type == "aws_cloudfront_distribution"
]

_attached_via_association := {n |
	some a in associations
	some n in _refs(object.get(_after(a), "web_acl_arn", ""), "aws_wafv2_web_acl")
}

_attached_via_cloudfront := {n |
	some d in distributions
	some n in _refs(object.get(_after(d), "web_acl_id", ""), "aws_wafv2_web_acl")
}

attached_acls := _attached_via_association | _attached_via_cloudfront

default has_web_acl := false

default web_acl_is_attached := false

default web_acl_has_rules := false

default web_acl_logging_configured := false

has_web_acl if {
	count(web_acls) > 0
}

web_acl_is_attached if {
	count(web_acls) > 0
	count({a.name | some a in web_acls} - attached_acls) == 0
}

_has_rule(r) if {
	count(_blocks(_after(r), "rule")) > 0
}

web_acl_has_rules if {
	count(web_acls) > 0
	count([r |
		some r in web_acls
		not _has_rule(r)
	]) == 0
}

web_acl_logging_configured if {
	count(web_acls) > 0
	count(logging_configs) > 0
}

valid if {
	has_web_acl
	web_acl_is_attached
	web_acl_has_rules
	web_acl_logging_configured
}

score := s if {
	points := [
		{"check": "has_web_acl", "weight": 25, "passed": has_web_acl},
		{"check": "web_acl_is_attached", "weight": 40, "passed": web_acl_is_attached},
		{"check": "web_acl_has_rules", "weight": 20, "passed": web_acl_has_rules},
		{"check": "web_acl_logging_configured", "weight": 15, "passed": web_acl_logging_configured},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_web_acl", "passed": has_web_acl, "severity": "medium", "message": "At least one aws_wafv2_web_acl must be defined (HC.22)", "control": "HC.22"},
		{"check": "web_acl_is_attached", "passed": web_acl_is_attached, "severity": "high", "message": "Every web ACL must be attached, through aws_wafv2_web_acl_association or a CloudFront web_acl_id; an unattached ACL inspects nothing (HC.22)", "control": "HC.22"},
		{"check": "web_acl_has_rules", "passed": web_acl_has_rules, "severity": "medium", "message": "Every web ACL must declare at least one rule (HC.22)", "control": "HC.22"},
		{"check": "web_acl_logging_configured", "passed": web_acl_logging_configured, "severity": "low", "message": "An aws_wafv2_web_acl_logging_configuration must record inspected requests (HC.22)", "control": "HC.22"},
	]

	some c in all
	not c.passed
]
