package cis_6_1_2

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

cifs_port := 445

open_cidrs := {"0.0.0.0/0", "::/0"}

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

_covers_cifs(rule, proto_key) if {
	some proto in _get(rule, proto_key)
	_all_protocols(proto)
}

_covers_cifs(rule, proto_key) if {
	some proto in _get(rule, proto_key)
	_relevant_protocol(proto)
	not _all_protocols(proto)
	some from in _get(rule, "from_port")
	some to in _get(rule, "to_port")
	to_number(from) <= cifs_port
	to_number(to) >= cifs_port
}

_open_to_world(rule, keys) if {
	some key in keys
	some cidr in _get(rule, key)
	sprintf("%v", [cidr]) in open_cidrs
}

sg_cidr_keys := ["cidr_blocks", "ipv6_cidr_blocks"]

vpc_rule_cidr_keys := ["cidr_ipv4", "cidr_ipv6"]

acl_cidr_keys := ["cidr_block", "ipv6_cidr_block"]

_unrestricted_cifs if {
	some sg in security_groups
	some rule in _blocks(_after(sg), "ingress")
	_covers_cifs(rule, "protocol")
	_open_to_world(rule, sg_cidr_keys)
}

_unrestricted_cifs if {
	some r in sg_rules
	some t in _attr(r, "type")
	lower(sprintf("%v", [t])) == "ingress"
	_covers_cifs(_after(r), "protocol")
	_open_to_world(_after(r), sg_cidr_keys)
}

_unrestricted_cifs if {
	some r in vpc_ingress_rules
	_covers_cifs(_after(r), "ip_protocol")
	_open_to_world(_after(r), vpc_rule_cidr_keys)
}

_unrestricted_cifs if {
	some acl in network_acls
	some entry in _blocks(_after(acl), "ingress")
	_acl_allows(entry)
	_covers_cifs(entry, "protocol")
	_open_to_world(entry, acl_cidr_keys)
}

_unrestricted_cifs if {
	some r in acl_rules
	not _is_egress_rule(r)
	_acl_allows(_after(r))
	_covers_cifs(_after(r), "protocol")
	_open_to_world(_after(r), acl_cidr_keys)
}

_acl_allows(entry) if {
	some a in _get(entry, "action")
	lower(sprintf("%v", [a])) == "allow"
}

_acl_allows(entry) if {
	some a in _get(entry, "rule_action")
	lower(sprintf("%v", [a])) == "allow"
}

_is_egress_rule(r) if {
	some v in _attr(r, "egress")
	v == true
}

default has_network_controls := false

default no_unrestricted_cifs_ingress := false

has_network_controls if {
	(((count(security_groups) + count(sg_rules)) + count(vpc_ingress_rules)) + count(network_acls)) + count(acl_rules) > 0
}

no_unrestricted_cifs_ingress if {
	has_network_controls
	not _unrestricted_cifs
}

valid if {
	has_network_controls
	no_unrestricted_cifs_ingress
}

score := s if {
	points := [
		{"check": "has_network_controls", "weight": 20, "passed": has_network_controls},
		{"check": "no_unrestricted_cifs_ingress", "weight": 80, "passed": no_unrestricted_cifs_ingress},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_network_controls", "passed": has_network_controls, "severity": "critical", "message": "At least one security group or network ACL must be defined (CIS 6.1.2)", "control": "6.1.2"},
		{"check": "no_unrestricted_cifs_ingress", "passed": no_unrestricted_cifs_ingress, "severity": "critical", "message": "No security group or network ACL may allow 0.0.0.0/0 or ::/0 to reach port 445 (CIFS/SMB) (CIS 6.1.2)", "control": "6.1.2"},
	]

	some c in all
	not c.passed
]
