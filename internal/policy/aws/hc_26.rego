package hc_26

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

log_groups := [r |
	some r in input.resource_changes
	r.type == "aws_cloudwatch_log_group"
]

default has_cloudtrail := false

default logs_group_configured := false

default logs_role_configured := false

default log_group_defined_in_configuration := false

has_cloudtrail if {
	count(trails) > 0
}

_set(r, key) if {
	some v in _attr(r, key)
	v != null
	v != ""
}

logs_group_configured if {
	count(trails) > 0
	count([r |
		some r in trails
		not _set(r, "cloud_watch_logs_group_arn")
	]) == 0
}

logs_role_configured if {
	count(trails) > 0
	count([r |
		some r in trails
		not _set(r, "cloud_watch_logs_role_arn")
	]) == 0
}

log_group_defined_in_configuration if {
	count(trails) > 0
	some t in trails
	some n in _refs(object.get(_after(t), "cloud_watch_logs_group_arn", ""), "aws_cloudwatch_log_group")
	some lg in log_groups
	lg.name == n
}

valid if {
	has_cloudtrail
	logs_group_configured
	logs_role_configured
	log_group_defined_in_configuration
}

score := s if {
	points := [
		{"check": "has_cloudtrail", "weight": 20, "passed": has_cloudtrail},
		{"check": "logs_group_configured", "weight": 40, "passed": logs_group_configured},
		{"check": "logs_role_configured", "weight": 25, "passed": logs_role_configured},
		{"check": "log_group_defined_in_configuration", "weight": 15, "passed": log_group_defined_in_configuration},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_cloudtrail", "passed": has_cloudtrail, "severity": "high", "message": "An aws_cloudtrail resource must be defined (HC.26)", "control": "HC.26"},
		{"check": "logs_group_configured", "passed": logs_group_configured, "severity": "high", "message": "Every trail must set cloud_watch_logs_group_arn; without it the metric filters of CIS 5.1 to 5.15 evaluate an empty stream (HC.26)", "control": "HC.26"},
		{"check": "logs_role_configured", "passed": logs_role_configured, "severity": "high", "message": "Every trail must set cloud_watch_logs_role_arn so CloudTrail may write into the log group (HC.26)", "control": "HC.26"},
		{"check": "log_group_defined_in_configuration", "passed": log_group_defined_in_configuration, "severity": "medium", "message": "The referenced aws_cloudwatch_log_group must exist in the same configuration (HC.26)", "control": "HC.26"},
	]

	some c in all
	not c.passed
]
