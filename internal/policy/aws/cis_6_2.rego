package cis_6_2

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

open_ipv4 := "0.0.0.0/0"

network_acls := [r |
	some r in input.resource_changes
	r.type in {"aws_network_acl", "aws_default_network_acl"}
]

acl_rules := [r |
	some r in input.resource_changes
	r.type == "aws_network_acl_rule"
]

_all_protocols(proto) if {
	lower(sprintf("%v", [proto])) in {"-1", "all"}
}

_relevant_protocol(proto) if {
	lower(sprintf("%v", [proto])) in {"tcp", "udp", "-1", "all", "6", "17"}
}

_entry_covers_port(entry, port) if {
	some proto in _get(entry, "protocol")
	_all_protocols(proto)
}

_entry_covers_port(entry, port) if {
	some proto in _get(entry, "protocol")
	_relevant_protocol(proto)
	not _all_protocols(proto)
	some from in _get(entry, "from_port")
	some to in _get(entry, "to_port")
	to_number(from) <= port
	to_number(to) >= port
}

_entry_allows(entry) if {
	some a in _get(entry, "action")
	lower(sprintf("%v", [a])) == "allow"
}

_entry_allows(entry) if {
	some a in _get(entry, "rule_action")
	lower(sprintf("%v", [a])) == "allow"
}

_entry_open_ipv4(entry) if {
	some cidr in _get(entry, "cidr_block")
	sprintf("%v", [cidr]) == open_ipv4
}

_unrestricted_admin_ingress if {
	some acl in network_acls
	some entry in _blocks(_after(acl), "ingress")
	some port in admin_ports
	_entry_allows(entry)
	_entry_covers_port(entry, port)
	_entry_open_ipv4(entry)
}

_unrestricted_admin_ingress if {
	some r in acl_rules
	not _is_egress_rule(r)
	some port in admin_ports
	_entry_allows(_after(r))
	_entry_covers_port(_after(r), port)
	_entry_open_ipv4(_after(r))
}

_is_egress_rule(r) if {
	some v in _attr(r, "egress")
	v == true
}

default has_network_acl := false

default no_unrestricted_admin_ingress := false

has_network_acl if {
	count(network_acls) + count(acl_rules) > 0
}

no_unrestricted_admin_ingress if {
	has_network_acl
	not _unrestricted_admin_ingress
}

valid if {
	has_network_acl
	no_unrestricted_admin_ingress
}

score := s if {
	points := [
		{"check": "has_network_acl", "weight": 20, "passed": has_network_acl},
		{"check": "no_unrestricted_admin_ingress", "weight": 80, "passed": no_unrestricted_admin_ingress},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_network_acl", "passed": has_network_acl, "severity": "high", "message": "At least one aws_network_acl must be defined (CIS 6.2)", "control": "6.2"},
		{"check": "no_unrestricted_admin_ingress", "passed": no_unrestricted_admin_ingress, "severity": "high", "message": "No network ACL allow entry may permit 0.0.0.0/0 to reach port 22 (SSH) or 3389 (RDP) (CIS 6.2)", "control": "6.2"},
	]

	some c in all
	not c.passed
]
