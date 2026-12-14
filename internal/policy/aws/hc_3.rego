package hc_3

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

subnets := [r |
	some r in input.resource_changes
	r.type == "aws_subnet"
]

instances := [r |
	some r in input.resource_changes
	r.type == "aws_instance"
]

default has_subnet := false

default no_auto_assign_public_ip := false

default instances_not_publicly_addressed := false

has_subnet if {
	count(subnets) > 0
}

_enabled(r, key) if {
	some v in _attr(r, key)
	v == true
}

no_auto_assign_public_ip if {
	count(subnets) > 0
	count([r |
		some r in subnets
		_enabled(r, "map_public_ip_on_launch")
	]) == 0
}

instances_not_publicly_addressed if {
	count(subnets) > 0
	count([r |
		some r in instances
		_enabled(r, "associate_public_ip_address")
	]) == 0
}

valid if {
	has_subnet
	no_auto_assign_public_ip
	instances_not_publicly_addressed
}

score := s if {
	points := [
		{"check": "has_subnet", "weight": 25, "passed": has_subnet},
		{"check": "no_auto_assign_public_ip", "weight": 50, "passed": no_auto_assign_public_ip},
		{"check": "instances_not_publicly_addressed", "weight": 25, "passed": instances_not_publicly_addressed},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_subnet", "passed": has_subnet, "severity": "medium", "message": "At least one aws_subnet must be defined (HC.3)", "control": "HC.3"},
		{"check": "no_auto_assign_public_ip", "passed": no_auto_assign_public_ip, "severity": "medium", "message": "No subnet may set map_public_ip_on_launch = true; instances would become internet addressable by default (HC.3)", "control": "HC.3"},
		{"check": "instances_not_publicly_addressed", "passed": instances_not_publicly_addressed, "severity": "medium", "message": "No aws_instance may set associate_public_ip_address = true (HC.3)", "control": "HC.3"},
	]

	some c in all
	not c.passed
]
