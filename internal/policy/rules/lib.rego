package terrafy.lib

import rego.v1

# resources returns managed resources of a type.
resources(t) := [r | some r in input.resources; r.type == t; r.mode == "managed"]

# datas returns data sources of a type.
datas(t) := [r | some r in input.resources; r.type == t; r.mode == "data"]

unknown(r, key) if key in r.unknown

# val returns a known attribute value or the provider default.
val(r, key, default_value) := v if {
	not unknown(r, key)
	v := r.values[key]
	v != null
} else := default_value

# text returns an attribute as text: the value when it is known, else the
# expression source (with its literal parts), else "".
text(r, key) := v if {
	v := r.values[key]
	is_string(v)
} else := s if {
	s := object.get(object.get(r, "source", {}), key, "")
} else := ""

# known_false is true only when an attribute is explicitly false.
known_false(r, key) if {
	not unknown(r, key)
	r.values[key] == false
}

# first returns the first nested block of a resource or an empty object.
first(obj, key) := b if {
	blocks := object.get(obj, key, [])
	count(blocks) > 0
	b := blocks[0]
} else := {}

public_cidr(c) if c in {"0.0.0.0/0", "::/0"}

public_source(s) if lower(s) in {"*", "0.0.0.0/0", "::/0", "internet", "any"}

admin_ports := {22, 3389}

# covers reports whether a numeric range includes an administration port.
covers_admin(from, to) if {
	some p in admin_ports
	from <= p
	p <= to
}

covers_admin(from, to) if {
	from == 0
	to == 0
}

# referenced reports whether any resource of type t references addr in attribute attr.
referenced(addr, t, attr) if {
	some o in input.resources
	o.type == t
	addr in object.get(o.refs, attr, [])
}

# instances is the number of instances a block creates: a literal count or
# for_each size, else 1.
instances(r) := n if {
	n := r.values["count"]
	is_number(n)
} else := n if {
	fe := r.values.for_each
	not is_number(fe)
	n := count(fe)
} else := 1

finding(id, r, severity, profile, title, fix) := {
	"id": id,
	"address": r.address,
	"type": r.type,
	"file": object.get(r, "file", ""),
	"line": object.get(r, "line", 0),
	"severity": severity,
	"profile": profile,
	"title": title,
	"fix": fix,
}
