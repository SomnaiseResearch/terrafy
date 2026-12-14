package hc_2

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

sensitive_ports := {
	21,
	23,
	135,
	139,
	1433,
	1521,
	2049,
	3306,
	5432,
	5439,
	5601,
	6379,
	9200,
	9300,
	11211,
	27017,
	27018,
}

open_cidrs := {"0.0.0.0/0", "::/0"}

cidr_keys := ["cidr_blocks", "ipv6_cidr_blocks", "cidr_ipv4", "cidr_ipv6"]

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

ingress_rules := array.concat(
	array.concat(
		[rule |
			some sg in security_groups
			some rule in _blocks(_after(sg), "ingress")
		],
		[_after(r) |
			some r in sg_rules
			some t in _attr(r, "type")
			lower(sprintf("%v", [t])) == "ingress"
		],
	),
	[_after(r) | some r in vpc_ingress_rules],
)

_protocol_values(rule) := vals if {
	vals := array.concat(_get(rule, "protocol"), _get(rule, "ip_protocol"))
}

_all_protocols(rule) if {
	some proto in _protocol_values(rule)
	lower(sprintf("%v", [proto])) in {"-1", "all"}
}

_relevant_protocol(rule) if {
	some proto in _protocol_values(rule)
	lower(sprintf("%v", [proto])) in {"tcp", "udp", "-1", "all", "6", "17"}
}

_open_to_world(rule) if {
	some key in cidr_keys
	some cidr in _get(rule, key)
	sprintf("%v", [cidr]) in open_cidrs
}

_covers_port(rule, port) if {
	_all_protocols(rule)
}

_covers_port(rule, port) if {
	_relevant_protocol(rule)
	not _all_protocols(rule)
	some from in _get(rule, "from_port")
	some to in _get(rule, "to_port")
	to_number(from) <= port
	to_number(to) >= port
}

_public_data_store_port if {
	some rule in ingress_rules
	some port in sensitive_ports
	_covers_port(rule, port)
	_open_to_world(rule)
}

_opens_every_port(rule) if {
	_all_protocols(rule)
}

_opens_every_port(rule) if {
	some from in _get(rule, "from_port")
	some to in _get(rule, "to_port")
	to_number(from) <= 1
	to_number(to) >= 65535
}

_all_ports_public if {
	some rule in ingress_rules
	_opens_every_port(rule)
	_open_to_world(rule)
}

default has_security_group := false

default no_public_data_store_ports := false

default no_all_ports_open_to_internet := false

has_security_group if {
	(count(security_groups) + count(sg_rules)) + count(vpc_ingress_rules) > 0
}

no_public_data_store_ports if {
	has_security_group
	not _public_data_store_port
}

no_all_ports_open_to_internet if {
	has_security_group
	not _all_ports_public
}

valid if {
	has_security_group
	no_public_data_store_ports
	no_all_ports_open_to_internet
}

score := s if {
	points := [
		{"check": "has_security_group", "weight": 20, "passed": has_security_group},
		{"check": "no_public_data_store_ports", "weight": 50, "passed": no_public_data_store_ports},
		{"check": "no_all_ports_open_to_internet", "weight": 30, "passed": no_all_ports_open_to_internet},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_security_group", "passed": has_security_group, "severity": "critical", "message": "At least one security group must be defined (HC.2)", "control": "HC.2"},
		{"check": "no_public_data_store_ports", "passed": no_public_data_store_ports, "severity": "critical", "message": "A security group exposes a database, cache, search or file service port to 0.0.0.0/0 or ::/0 (HC.2)", "control": "HC.2"},
		{"check": "no_all_ports_open_to_internet", "passed": no_all_ports_open_to_internet, "severity": "critical", "message": "A security group opens the entire port range to the internet (HC.2)", "control": "HC.2"},
	]

	some c in all
	not c.passed
]
