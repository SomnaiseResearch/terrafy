package cis_5_14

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

_values(o, k) := [sprintf("%v", [v]) |
	some v in _l(object.get(o, k, null))
]

signature_tokens := {
	"createvpc",
	"deletevpc",
	"modifyvpcattribute",
	"acceptvpcpeeringconnection",
	"createvpcpeeringconnection",
	"deletevpcpeeringconnection",
	"rejectvpcpeeringconnection",
	"attachclassiclinkvpc",
	"detachclassiclinkvpc",
	"enablevpcclassiclink",
	"disablevpcclassiclink",
}

metric_filters := [r |
	some r in input.resource_changes
	r.type == "aws_cloudwatch_log_metric_filter"
]

metric_alarms := [r |
	some r in input.resource_changes
	r.type == "aws_cloudwatch_metric_alarm"
]

matching_filters := [f |
	some f in metric_filters
	some p in _attr(f, "pattern")
	some tok in signature_tokens
	contains(lower(sprintf("%v", [p])), tok)
]

signature_metrics := {n |
	some f in matching_filters
	some mt in _blocks(_after(f), "metric_transformation")
	some n in _values(mt, "name")
}

default has_metric_filter := false

default filter_pattern_matches := false

default filter_targets_log_group := false

default alarm_wired_to_filter := false

has_metric_filter if {
	count(metric_filters) > 0
}

filter_pattern_matches if {
	count(matching_filters) > 0
}

filter_targets_log_group if {
	some f in matching_filters
	some v in _attr(f, "log_group_name")
	v != null
	v != ""
}

alarm_wired_to_filter if {
	some a in metric_alarms
	some name in _attr(a, "metric_name")
	sprintf("%v", [name]) in signature_metrics
	count(_attr(a, "alarm_actions")) > 0
}

valid if {
	has_metric_filter
	filter_pattern_matches
	filter_targets_log_group
	alarm_wired_to_filter
}

score := s if {
	points := [
		{"check": "has_metric_filter", "weight": 15, "passed": has_metric_filter},
		{"check": "filter_pattern_matches", "weight": 35, "passed": filter_pattern_matches},
		{"check": "filter_targets_log_group", "weight": 15, "passed": filter_targets_log_group},
		{"check": "alarm_wired_to_filter", "weight": 35, "passed": alarm_wired_to_filter},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_metric_filter", "passed": has_metric_filter, "severity": "high", "message": "An aws_cloudwatch_log_metric_filter resource must be defined (CIS 5.14)", "control": "5.14"},
		{"check": "filter_pattern_matches", "passed": filter_pattern_matches, "severity": "high", "message": "A metric filter must match changes to VPCs and VPC peering connections (CIS 5.14)", "control": "5.14"},
		{"check": "filter_targets_log_group", "passed": filter_targets_log_group, "severity": "medium", "message": "The metric filter must set log_group_name so it evaluates the CloudTrail log stream (CIS 5.14)", "control": "5.14"},
		{"check": "alarm_wired_to_filter", "passed": alarm_wired_to_filter, "severity": "high", "message": "An aws_cloudwatch_metric_alarm must watch the metric published by that filter and declare at least one alarm_action (CIS 5.14)", "control": "5.14"},
	]

	some c in all
	not c.passed
]
