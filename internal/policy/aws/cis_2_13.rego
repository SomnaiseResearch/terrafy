package cis_2_13

import future.keywords.if
import future.keywords.in

default valid := false

default score := 0

default violations := []

user_inline_policies := [r |
	some r in input.resource_changes
	r.type == "aws_iam_user_policy"
]

user_policy_attachments := [r |
	some r in input.resource_changes
	r.type == "aws_iam_user_policy_attachment"
]

legacy_attachments_with_users := [r |
	some r in input.resource_changes
	r.type == "aws_iam_policy_attachment"
	u := object.get(object.get(r, ["change", "after"], {}), "users", null)
	u != null
	u != []
]

default no_inline_user_policies := false

default no_direct_managed_policy_attachments := false

no_inline_user_policies if {
	count(user_inline_policies) == 0
}

no_direct_managed_policy_attachments if {
	count(user_policy_attachments) == 0
	count(legacy_attachments_with_users) == 0
}

valid if {
	no_inline_user_policies
	no_direct_managed_policy_attachments
}

score := s if {
	points := [
		{"check": "no_inline_user_policies", "weight": 50, "passed": no_inline_user_policies},
		{"check": "no_direct_managed_policy_attachments", "weight": 50, "passed": no_direct_managed_policy_attachments},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "no_inline_user_policies", "passed": no_inline_user_policies, "severity": "medium", "message": "IAM users must not have inline policies; grant permissions through groups instead (CIS 2.13)", "control": "2.13"},
		{"check": "no_direct_managed_policy_attachments", "passed": no_direct_managed_policy_attachments, "severity": "medium", "message": "IAM users must not have managed policies attached directly; grant permissions through groups instead (CIS 2.13)", "control": "2.13"},
	]

	some c in all
	not c.passed
]
