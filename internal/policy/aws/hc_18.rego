package hc_18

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

listeners := [r |
	some r in input.resource_changes
	r.type in {"aws_lb_listener", "aws_alb_listener"}
]

encrypted_protocols := {"https", "tls"}

deprecated_policy_markers := {"tls-1-0", "tls-1-1", "2015-05", "2016-08", "tls10", "tls11"}

_protocol(r) := p if {
	some v in _attr(r, "protocol")
	p := lower(sprintf("%v", [v]))
}

_terminates_tls(r) if {
	_protocol(r) in encrypted_protocols
}

_redirects_to_https(r) if {
	some action in _blocks(_after(r), "default_action")
	some t in _get(action, "type")
	lower(sprintf("%v", [t])) == "redirect"
	some redirect in _blocks(action, "redirect")
	some proto in _get(redirect, "protocol")
	upper(sprintf("%v", [proto])) == "HTTPS"
}

default has_listener := false

default listeners_terminate_tls_or_redirect := false

default tls_listeners_have_certificate := false

default modern_ssl_policy := false

has_listener if {
	count(listeners) > 0
}

_listener_ok(r) if {
	_terminates_tls(r)
}

_listener_ok(r) if {
	_redirects_to_https(r)
}

listeners_terminate_tls_or_redirect if {
	count(listeners) > 0
	count([r |
		some r in listeners
		not _listener_ok(r)
	]) == 0
}

_has_certificate(r) if {
	some v in _attr(r, "certificate_arn")
	v != null
	v != ""
}

tls_listeners_have_certificate if {
	count(listeners) > 0
	count([r |
		some r in listeners
		_terminates_tls(r)
		not _has_certificate(r)
	]) == 0
}

_deprecated_policy(r) if {
	some v in _attr(r, "ssl_policy")
	some marker in deprecated_policy_markers
	contains(lower(sprintf("%v", [v])), marker)
}

modern_ssl_policy if {
	count(listeners) > 0
	count([r |
		some r in listeners
		_deprecated_policy(r)
	]) == 0
}

valid if {
	has_listener
	listeners_terminate_tls_or_redirect
	tls_listeners_have_certificate
	modern_ssl_policy
}

score := s if {
	points := [
		{"check": "has_listener", "weight": 20, "passed": has_listener},
		{"check": "listeners_terminate_tls_or_redirect", "weight": 40, "passed": listeners_terminate_tls_or_redirect},
		{"check": "tls_listeners_have_certificate", "weight": 20, "passed": tls_listeners_have_certificate},
		{"check": "modern_ssl_policy", "weight": 20, "passed": modern_ssl_policy},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_listener", "passed": has_listener, "severity": "high", "message": "At least one load balancer listener must be defined (HC.18)", "control": "HC.18"},
		{"check": "listeners_terminate_tls_or_redirect", "passed": listeners_terminate_tls_or_redirect, "severity": "high", "message": "Every listener must use HTTPS or TLS, or redirect plaintext traffic to HTTPS (HC.18)", "control": "HC.18"},
		{"check": "tls_listeners_have_certificate", "passed": tls_listeners_have_certificate, "severity": "high", "message": "Every TLS terminating listener must reference a certificate_arn (HC.18)", "control": "HC.18"},
		{"check": "modern_ssl_policy", "passed": modern_ssl_policy, "severity": "medium", "message": "No listener may use an ssl_policy that still permits TLS 1.0 or TLS 1.1 (HC.18)", "control": "HC.18"},
	]

	some c in all
	not c.passed
]
