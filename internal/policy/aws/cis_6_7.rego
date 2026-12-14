package cis_6_7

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

_blocks(o, k) := [b |
	some b in _l(object.get(o, k, null))
	is_object(b)
]

_get(o, k) := _l(object.get(o, k, null))

instances := [r |
	some r in input.resource_changes
	r.type == "aws_instance"
]

launch_templates := [r |
	some r in input.resource_changes
	r.type == "aws_launch_template"
]

compute := array.concat(instances, launch_templates)

default has_ec2_compute := false

default metadata_service_requires_tokens := false

has_ec2_compute if {
	count(compute) > 0
}

_imdsv2_required(r) if {
	some opts in _blocks(_after(r), "metadata_options")
	some v in _get(opts, "http_tokens")
	lower(sprintf("%v", [v])) == "required"
}

_imdsv2_required(r) if {
	some opts in _blocks(_after(r), "metadata_options")
	some v in _get(opts, "http_endpoint")
	lower(sprintf("%v", [v])) == "disabled"
}

metadata_service_requires_tokens if {
	count(compute) > 0
	count([r |
		some r in compute
		not _imdsv2_required(r)
	]) == 0
}

valid if {
	has_ec2_compute
	metadata_service_requires_tokens
}

score := s if {
	points := [
		{"check": "has_ec2_compute", "weight": 20, "passed": has_ec2_compute},
		{"check": "metadata_service_requires_tokens", "weight": 80, "passed": metadata_service_requires_tokens},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_ec2_compute", "passed": has_ec2_compute, "severity": "high", "message": "At least one aws_instance or aws_launch_template must be defined (CIS 6.7)", "control": "6.7"},
		{"check": "metadata_service_requires_tokens", "passed": metadata_service_requires_tokens, "severity": "high", "message": "Every instance and launch template must set metadata_options.http_tokens = \"required\" to enforce IMDSv2 (CIS 6.7)", "control": "6.7"},
	]

	some c in all
	not c.passed
]
