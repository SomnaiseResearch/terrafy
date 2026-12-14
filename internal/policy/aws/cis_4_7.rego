package cis_4_7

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

vpcs := [r |
	some r in input.resource_changes
	r.type == "aws_vpc"
]

flow_logs := [r |
	some r in input.resource_changes
	r.type == "aws_flow_log"
]

monitored_vpcs := {n |
	some fl in flow_logs
	some n in _refs(object.get(_after(fl), "vpc_id", ""), "aws_vpc")
}

default has_vpc := false

default has_flow_log := false

default all_vpcs_have_flow_logs := false

default flow_logs_capture_rejects := false

has_vpc if {
	count(vpcs) > 0
}

has_flow_log if {
	count(flow_logs) > 0
}

all_vpcs_have_flow_logs if {
	count(vpcs) > 0
	count({v.name | some v in vpcs} - monitored_vpcs) == 0
}

_captures_rejects(r) if {
	some v in _attr(r, "traffic_type")
	upper(sprintf("%v", [v])) in {"ALL", "REJECT"}
}

flow_logs_capture_rejects if {
	count(flow_logs) > 0
	count([r |
		some r in flow_logs
		not _captures_rejects(r)
	]) == 0
}

valid if {
	has_vpc
	has_flow_log
	all_vpcs_have_flow_logs
	flow_logs_capture_rejects
}

score := s if {
	points := [
		{"check": "has_vpc", "weight": 15, "passed": has_vpc},
		{"check": "has_flow_log", "weight": 25, "passed": has_flow_log},
		{"check": "all_vpcs_have_flow_logs", "weight": 40, "passed": all_vpcs_have_flow_logs},
		{"check": "flow_logs_capture_rejects", "weight": 20, "passed": flow_logs_capture_rejects},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_vpc", "passed": has_vpc, "severity": "medium", "message": "At least one aws_vpc must be defined (CIS 4.7)", "control": "4.7"},
		{"check": "has_flow_log", "passed": has_flow_log, "severity": "medium", "message": "An aws_flow_log resource must be defined (CIS 4.7)", "control": "4.7"},
		{"check": "all_vpcs_have_flow_logs", "passed": all_vpcs_have_flow_logs, "severity": "medium", "message": "Every aws_vpc must be referenced by an aws_flow_log (CIS 4.7)", "control": "4.7"},
		{"check": "flow_logs_capture_rejects", "passed": flow_logs_capture_rejects, "severity": "low", "message": "Flow logs must use traffic_type ALL or REJECT so denied connection attempts are recorded (CIS 4.7)", "control": "4.7"},
	]

	some c in all
	not c.passed
]
