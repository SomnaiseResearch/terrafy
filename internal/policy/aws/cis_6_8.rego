package cis_6_8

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

vpcs := [r |
	some r in input.resource_changes
	r.type == "aws_vpc"
]

endpoints := [r |
	some r in input.resource_changes
	r.type == "aws_vpc_endpoint"
]

served_vpcs := {n |
	some e in endpoints
	some n in _refs(object.get(_after(e), "vpc_id", ""), "aws_vpc")
}

default has_vpc := false

default has_vpc_endpoint := false

default all_vpcs_have_endpoints := false

has_vpc if {
	count(vpcs) > 0
}

has_vpc_endpoint if {
	count(endpoints) > 0
}

all_vpcs_have_endpoints if {
	count(vpcs) > 0
	count({v.name | some v in vpcs} - served_vpcs) == 0
}

valid if {
	has_vpc
	has_vpc_endpoint
	all_vpcs_have_endpoints
}

score := s if {
	points := [
		{"check": "has_vpc", "weight": 20, "passed": has_vpc},
		{"check": "has_vpc_endpoint", "weight": 45, "passed": has_vpc_endpoint},
		{"check": "all_vpcs_have_endpoints", "weight": 35, "passed": all_vpcs_have_endpoints},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_vpc", "passed": has_vpc, "severity": "medium", "message": "At least one aws_vpc must be defined (CIS 6.8)", "control": "6.8"},
		{"check": "has_vpc_endpoint", "passed": has_vpc_endpoint, "severity": "medium", "message": "An aws_vpc_endpoint resource must provide private access to AWS services (CIS 6.8)", "control": "6.8"},
		{"check": "all_vpcs_have_endpoints", "passed": all_vpcs_have_endpoints, "severity": "medium", "message": "Every aws_vpc must be served by at least one VPC endpoint (CIS 6.8)", "control": "6.8"},
	]

	some c in all
	not c.passed
]
