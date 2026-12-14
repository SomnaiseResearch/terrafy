package hc_19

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

encrypted_protocols := {"https", "tls"}

all_target_groups := [r |
	some r in input.resource_changes
	r.type in {"aws_lb_target_group", "aws_alb_target_group"}
]

_is_lambda_target(r) if {
	some v in _attr(r, "target_type")
	lower(sprintf("%v", [v])) == "lambda"
}

target_groups := [r |
	some r in all_target_groups
	not _is_lambda_target(r)
]

default has_target_group := false

default backend_protocol_encrypted := false

default health_check_protocol_encrypted := false

has_target_group if {
	count(all_target_groups) > 0
}

_backend_encrypted(r) if {
	some v in _attr(r, "protocol")
	lower(sprintf("%v", [v])) in encrypted_protocols
}

backend_protocol_encrypted if {
	count(all_target_groups) > 0
	count([r |
		some r in target_groups
		not _backend_encrypted(r)
	]) == 0
}

_plaintext_health_check(r) if {
	some hc in _blocks(_after(r), "health_check")
	some v in _get(hc, "protocol")
	not lower(sprintf("%v", [v])) in encrypted_protocols
}

health_check_protocol_encrypted if {
	count(all_target_groups) > 0
	count([r |
		some r in target_groups
		_plaintext_health_check(r)
	]) == 0
}

valid if {
	has_target_group
	backend_protocol_encrypted
	health_check_protocol_encrypted
}

score := s if {
	points := [
		{"check": "has_target_group", "weight": 25, "passed": has_target_group},
		{"check": "backend_protocol_encrypted", "weight": 45, "passed": backend_protocol_encrypted},
		{"check": "health_check_protocol_encrypted", "weight": 30, "passed": health_check_protocol_encrypted},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_target_group", "passed": has_target_group, "severity": "medium", "message": "At least one load balancer target group must be defined (HC.19)", "control": "HC.19"},
		{"check": "backend_protocol_encrypted", "passed": backend_protocol_encrypted, "severity": "medium", "message": "Every target group must use HTTPS or TLS to reach its targets; terminating TLS at the load balancer and forwarding plaintext leaves the internal leg readable (HC.19)", "control": "HC.19"},
		{"check": "health_check_protocol_encrypted", "passed": health_check_protocol_encrypted, "severity": "low", "message": "No health_check may use a plaintext protocol (HC.19)", "control": "HC.19"},
	]

	some c in all
	not c.passed
]
