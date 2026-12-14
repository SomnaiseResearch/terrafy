package cis_6_4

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

admin_ports := {22, 3389}

open_ipv6 := "::/0"

security_groups := [r |
	some r in input.resource_changes
	r.type == "aws_security_group"
]

sg_rules := [r |
	some r in input.resource_changes
	r.type == "aws_security_group_rule"
]

vpc_ingress_rules := [r |
	some r in input.resource_changes
	r.type == "aws_vpc_security_group_ingress_rule"
]

_all_protocols(proto) if {
	lower(sprintf("%v", [proto])) in {"-1", "all"}
}

_relevant_protocol(proto) if {
	lower(sprintf("%v", [proto])) in {"tcp", "udp", "-1", "all", "6", "17"}
}

_rule_covers_port(rule, proto_key, port) if {
	some proto in _get(rule, proto_key)
	_all_protocols(proto)
}

_rule_covers_port(rule, proto_key, port) if {
	some proto in _get(rule, proto_key)
	_relevant_protocol(proto)
	not _all_protocols(proto)
	some from in _get(rule, "from_port")
	some to in _get(rule, "to_port")
	to_number(from) <= port
	to_number(to) >= port
}

_rule_opens_ipv6(rule, cidr_key) if {
	some cidr in _get(rule, cidr_key)
	sprintf("%v", [cidr]) == open_ipv6
}

_unrestricted_ipv6_ingress if {
	some sg in security_groups
	some rule in _blocks(_after(sg), "ingress")
	some port in admin_ports
	_rule_covers_port(rule, "protocol", port)
	_rule_opens_ipv6(rule, "ipv6_cidr_blocks")
}

_unrestricted_ipv6_ingress if {
	some r in sg_rules
	some t in _attr(r, "type")
	lower(sprintf("%v", [t])) == "ingress"
	some port in admin_ports
	_rule_covers_port(_after(r), "protocol", port)
	_rule_opens_ipv6(_after(r), "ipv6_cidr_blocks")
}

_unrestricted_ipv6_ingress if {
	some r in vpc_ingress_rules
	some port in admin_ports
	_rule_covers_port(_after(r), "ip_protocol", port)
	_rule_opens_ipv6(_after(r), "cidr_ipv6")
}

default has_security_group := false

default no_unrestricted_ipv6_admin_ingress := false

has_security_group if {
	(count(security_groups) + count(sg_rules)) + count(vpc_ingress_rules) > 0
}

no_unrestricted_ipv6_admin_ingress if {
	has_security_group
	not _unrestricted_ipv6_ingress
}

valid if {
	has_security_group
	no_unrestricted_ipv6_admin_ingress
}

score := s if {
	points := [
		{"check": "has_security_group", "weight": 20, "passed": has_security_group},
		{"check": "no_unrestricted_ipv6_admin_ingress", "weight": 80, "passed": no_unrestricted_ipv6_admin_ingress},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_security_group", "passed": has_security_group, "severity": "critical", "message": "At least one security group must be defined (CIS 6.4)", "control": "6.4"},
		{"check": "no_unrestricted_ipv6_admin_ingress", "passed": no_unrestricted_ipv6_admin_ingress, "severity": "critical", "message": "No security group may allow ingress from ::/0 to port 22 (SSH) or 3389 (RDP) (CIS 6.4)", "control": "6.4"},
	]

	some c in all
	not c.passed
]
