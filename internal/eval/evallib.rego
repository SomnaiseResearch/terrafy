package terrafy.evallib

import data.terrafy.lib
import rego.v1

# refs_type holds when attribute attr of r references a resource of type t.
refs_type(r, attr, t) if {
	some a in object.get(r.refs, attr, [])
	startswith(a, concat("", [t, "."]))
}

# refs_addr holds when attribute attr of r references the address addr.
refs_addr(r, attr, addr) if addr in object.get(r.refs, attr, [])

# uncertain holds when the number of instances is not known statically.
uncertain(r) if lib.unknown(r, "count")

uncertain(r) if lib.unknown(r, "for_each")

# total counts instances of a resource type; uncertain blocks count as one.
total(t) := sum([lib.instances(r) | some r in lib.resources(t)])

any_uncertain(t) if {
	some r in lib.resources(t)
	uncertain(r)
}

# at_least holds when type t has at least n instances or cannot be counted.
at_least(t, n) if total(t) >= n

at_least(t, n) if any_uncertain(t)

norm(s) := lower(replace(s, " ", ""))

addresses := {r.address | some r in input.resources}

moved(from, to) if {
	some m in input.moved
	m.from == from
	m.to == to
}

# default_route holds when a route sends 0.0.0.0/0 through a resource of type t.
default_route(attr, t) if {
	some rt in lib.resources("aws_route_table")
	some route in object.get(rt.values, "route", [])
	object.get(route, "cidr_block", "") == "0.0.0.0/0"
	refs_type(rt, concat(".", ["route", attr]), t)
}

default_route(attr, t) if {
	some r in lib.resources("aws_route")
	lib.val(r, "destination_cidr_block", "") == "0.0.0.0/0"
	refs_type(r, attr, t)
}

# nsg_rules lists inline and standalone Azure network security rules.
nsg_rules contains rule if {
	some g in lib.resources("azurerm_network_security_group")
	some rule in object.get(g.values, "security_rule", [])
}

nsg_rules contains rule if {
	some r in lib.resources("azurerm_network_security_rule")
	rule := r.values
}

public_member(r) if lib.val(r, "member", "") in {"allUsers", "allAuthenticatedUsers"}

public_member(r) if {
	some m in lib.val(r, "members", [])
	m in {"allUsers", "allAuthenticatedUsers"}
}
