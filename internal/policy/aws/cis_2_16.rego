package cis_2_16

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

instances := [r |
	some r in input.resource_changes
	r.type == "aws_instance"
]

launch_templates := [r |
	some r in input.resource_changes
	r.type == "aws_launch_template"
]

default has_ec2_compute := false

default compute_uses_iam_instance_profile := false

has_ec2_compute if {
	count(instances) + count(launch_templates) > 0
}

_instance_ok(r) if {
	some v in _attr(r, "iam_instance_profile")
	v != null
	v != ""
}

_template_ok(r) if {
	some b in _blocks(_after(r), "iam_instance_profile")
	some key in ["name", "arn"]
	some v in _l(object.get(b, key, null))
	v != ""
}

compute_uses_iam_instance_profile if {
	has_ec2_compute
	count([r | some r in instances; not _instance_ok(r)]) == 0
	count([r | some r in launch_templates; not _template_ok(r)]) == 0
}

valid if {
	has_ec2_compute
	compute_uses_iam_instance_profile
}

score := s if {
	points := [
		{"check": "has_ec2_compute", "weight": 25, "passed": has_ec2_compute},
		{"check": "compute_uses_iam_instance_profile", "weight": 75, "passed": compute_uses_iam_instance_profile},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_ec2_compute", "passed": has_ec2_compute, "severity": "high", "message": "At least one aws_instance or aws_launch_template must be defined (CIS 2.16)", "control": "2.16"},
		{"check": "compute_uses_iam_instance_profile", "passed": compute_uses_iam_instance_profile, "severity": "high", "message": "Every EC2 instance and launch template must reference an IAM instance profile instead of embedded credentials (CIS 2.16)", "control": "2.16"},
	]

	some c in all
	not c.passed
]
