package cis_6_6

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

unrestricted_destinations := {"0.0.0.0/0", "::/0"}

peering_connections := [r |
	some r in input.resource_changes
	r.type in {"aws_vpc_peering_connection", "aws_vpc_peering_connection_accepter"}
]

routes := [r |
	some r in input.resource_changes
	r.type == "aws_route"
]

route_tables := [r |
	some r in input.resource_changes
	r.type == "aws_route_table"
]

inline_routes := [entry |
	some rt in route_tables
	some entry in _blocks(_after(rt), "route")
]

_targets_peering(entry) if {
	some v in _get(entry, "vpc_peering_connection_id")
	v != null
	v != ""
}

_destination_unrestricted(entry) if {
	some key in ["destination_cidr_block", "destination_ipv6_cidr_block"]
	some v in _get(entry, key)
	sprintf("%v", [v]) in unrestricted_destinations
}

default has_vpc_peering_connection := false

default peering_routes_are_specific := false

has_vpc_peering_connection if {
	count(peering_connections) > 0
}

_broad_peering_route if {
	some r in routes
	_targets_peering(_after(r))
	_destination_unrestricted(_after(r))
}

_broad_peering_route if {
	some entry in inline_routes
	_targets_peering(entry)
	_destination_unrestricted(entry)
}

peering_routes_are_specific if {
	has_vpc_peering_connection
	not _broad_peering_route
}

valid if {
	has_vpc_peering_connection
	peering_routes_are_specific
}

score := s if {
	points := [
		{"check": "has_vpc_peering_connection", "weight": 25, "passed": has_vpc_peering_connection},
		{"check": "peering_routes_are_specific", "weight": 75, "passed": peering_routes_are_specific},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_vpc_peering_connection", "passed": has_vpc_peering_connection, "severity": "medium", "message": "At least one aws_vpc_peering_connection must be defined (CIS 6.6)", "control": "6.6"},
		{"check": "peering_routes_are_specific", "passed": peering_routes_are_specific, "severity": "medium", "message": "Routes targeting a VPC peering connection must use specific destination CIDR blocks, not 0.0.0.0/0 or ::/0 (CIS 6.6)", "control": "6.6"},
	]

	some c in all
	not c.passed
]
