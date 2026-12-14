package cis_6_5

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

vpcs := [r |
	some r in input.resource_changes
	r.type == "aws_vpc"
]

default_groups := [r |
	some r in input.resource_changes
	r.type == "aws_default_security_group"
]

managed_vpcs := {n |
	some g in default_groups
	some n in _refs(object.get(_after(g), "vpc_id", ""), "aws_vpc")
}

default has_default_security_group := false

default default_group_has_no_rules := false

default all_vpcs_manage_default_group := false

has_default_security_group if {
	count(default_groups) > 0
}

_group_is_empty(r) if {
	count(_blocks(_after(r), "ingress")) == 0
	count(_blocks(_after(r), "egress")) == 0
}

default_group_has_no_rules if {
	count(default_groups) > 0
	count([r |
		some r in default_groups
		not _group_is_empty(r)
	]) == 0
}

all_vpcs_manage_default_group if {
	count(vpcs) > 0
	count({v.name | some v in vpcs} - managed_vpcs) == 0
}

valid if {
	has_default_security_group
	default_group_has_no_rules
	all_vpcs_manage_default_group
}

score := s if {
	points := [
		{"check": "has_default_security_group", "weight": 35, "passed": has_default_security_group},
		{"check": "default_group_has_no_rules", "weight": 40, "passed": default_group_has_no_rules},
		{"check": "all_vpcs_manage_default_group", "weight": 25, "passed": all_vpcs_manage_default_group},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_default_security_group", "passed": has_default_security_group, "severity": "high", "message": "An aws_default_security_group resource must bring the VPC default group under management (CIS 6.5)", "control": "6.5"},
		{"check": "default_group_has_no_rules", "passed": default_group_has_no_rules, "severity": "high", "message": "The managed default security group must declare no ingress and no egress rules (CIS 6.5)", "control": "6.5"},
		{"check": "all_vpcs_manage_default_group", "passed": all_vpcs_manage_default_group, "severity": "medium", "message": "Every aws_vpc must have its default security group restricted (CIS 6.5)", "control": "6.5"},
	]

	some c in all
	not c.passed
]
