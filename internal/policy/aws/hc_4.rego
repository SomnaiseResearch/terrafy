package hc_4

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

_doc(s) := d if {
	startswith(s, "${jsonencode(")
	endswith(s, ")}")
	d := json.unmarshal(substring(s, 13, count(s) - 15))
}

_doc(s) := d if {
	not startswith(s, "${")
	d := json.unmarshal(s)
}

_field(o, name) := v if {
	v := object.get(o, name, null)
	v != null
}

_field(o, name) := v if {
	object.get(o, name, null) == null
	v := object.get(o, lower(name), null)
	v != null
}

_statements(s) := [st |
	some st in _l(_field(_doc(s), "Statement"))
	is_object(st)
]

_vals(st, key) := {lower(sprintf("%v", [v])) |
	some v in _l(_field(st, key))
}

_allows(st) if {
	lower(sprintf("%v", [_field(st, "Effect")])) == "allow"
}

policy_documents := [doc |
	some r in input.resource_changes
	r.type in {
		"aws_iam_policy",
		"aws_iam_role_policy",
		"aws_iam_group_policy",
		"aws_iam_user_policy",
	}
	doc := sprintf("%v", [object.get(_after(r), "policy", "")])
]

_service_wildcard(action) if {
	parts := split(action, ":")
	count(parts) == 2
	parts[0] != "*"
	parts[1] == "*"
}

_read_only(action) if {
	parts := split(action, ":")
	count(parts) == 2
	some prefix in {"describe", "list", "get", "head", "batchget", "search", "query", "scan"}
	startswith(parts[1], prefix)
}

_mutating(action) if {
	contains(action, ":")
	not _read_only(action)
	not _service_wildcard(action)
	action != "*"
}

_has_service_wildcard if {
	some doc in policy_documents
	some st in _statements(doc)
	_allows(st)
	some action in _vals(st, "Action")
	_service_wildcard(action)
}

_has_unscoped_write if {
	some doc in policy_documents
	some st in _statements(doc)
	_allows(st)
	"*" in _vals(st, "Resource")
	some action in _vals(st, "Action")
	_mutating(action)
}

default no_service_wildcard_actions := false

default no_unscoped_write_permissions := false

no_service_wildcard_actions if {
	not _has_service_wildcard
}

no_unscoped_write_permissions if {
	not _has_unscoped_write
}

valid if {
	no_service_wildcard_actions
	no_unscoped_write_permissions
}

score := s if {
	points := [
		{"check": "no_service_wildcard_actions", "weight": 55, "passed": no_service_wildcard_actions},
		{"check": "no_unscoped_write_permissions", "weight": 45, "passed": no_unscoped_write_permissions},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "no_service_wildcard_actions", "passed": no_service_wildcard_actions, "severity": "high", "message": "An IAM policy grants an entire service (for example \"s3:*\"); enumerate the individual actions required (HC.4)", "control": "HC.4"},
		{"check": "no_unscoped_write_permissions", "passed": no_unscoped_write_permissions, "severity": "high", "message": "An IAM policy allows a mutating action against \"Resource\": \"*\"; scope write permissions to specific resource ARNs (HC.4)", "control": "HC.4"},
	]

	some c in all
	not c.passed
]
