package cis_2_20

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

policy_attachments := [r |
	some r in input.resource_changes
	r.type in {
		"aws_iam_role_policy_attachment",
		"aws_iam_user_policy_attachment",
		"aws_iam_group_policy_attachment",
		"aws_iam_policy_attachment",
	}
]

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

default no_cloudshell_full_access_attachment := false

default no_unrestricted_cloudshell_permissions := false

_attaches_cloudshell_full_access if {
	some r in policy_attachments
	some arn in _l(object.get(_after(r), "policy_arn", null))
	contains(lower(sprintf("%v", [arn])), "policy/awscloudshellfullaccess")
}

no_cloudshell_full_access_attachment if {
	not _attaches_cloudshell_full_access
}

_grants_full_cloudshell if {
	some doc in policy_documents
	some st in _statements(doc)
	_allows(st)
	"cloudshell:*" in _vals(st, "Action")
}

_grants_full_cloudshell if {
	some doc in policy_documents
	count(_statements(doc)) == 0
	regex.match(`(?i)"cloudshell:\*"`, doc)
}

no_unrestricted_cloudshell_permissions if {
	not _grants_full_cloudshell
}

valid if {
	no_cloudshell_full_access_attachment
	no_unrestricted_cloudshell_permissions
}

score := s if {
	points := [
		{"check": "no_cloudshell_full_access_attachment", "weight": 60, "passed": no_cloudshell_full_access_attachment},
		{"check": "no_unrestricted_cloudshell_permissions", "weight": 40, "passed": no_unrestricted_cloudshell_permissions},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "no_cloudshell_full_access_attachment", "passed": no_cloudshell_full_access_attachment, "severity": "medium", "message": "The AWS managed policy AWSCloudShellFullAccess must not be attached; it permits file transfer out of the account (CIS 2.20)", "control": "2.20"},
		{"check": "no_unrestricted_cloudshell_permissions", "passed": no_unrestricted_cloudshell_permissions, "severity": "medium", "message": "No policy may allow the cloudshell:* action (CIS 2.20)", "control": "2.20"},
	]

	some c in all
	not c.passed
]
