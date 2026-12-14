package hc_20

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

distributions := [r |
	some r in input.resource_changes
	r.type == "aws_cloudfront_distribution"
]

secure_viewer_policies := {"redirect-to-https", "https-only"}

modern_tls_versions := {
	"tlsv1.2_2018",
	"tlsv1.2_2019",
	"tlsv1.2_2021",
	"tlsv1.3",
	"tlsv1.3_2025",
}

_behaviors(r) := array.concat(
	_blocks(_after(r), "default_cache_behavior"),
	_blocks(_after(r), "ordered_cache_behavior"),
)

default has_distribution := false

default viewer_protocol_enforces_https := false

default minimum_tls_version_modern := false

default origin_connections_encrypted := false

has_distribution if {
	count(distributions) > 0
}

_insecure_behavior(r) if {
	some behavior in _behaviors(r)
	some policy in _get(behavior, "viewer_protocol_policy")
	not lower(sprintf("%v", [policy])) in secure_viewer_policies
}

_insecure_behavior(r) if {
	some behavior in _behaviors(r)
	count(_get(behavior, "viewer_protocol_policy")) == 0
}

viewer_protocol_enforces_https if {
	count(distributions) > 0
	count([r |
		some r in distributions
		_insecure_behavior(r)
	]) == 0
}

_modern_tls(r) if {
	some cert in _blocks(_after(r), "viewer_certificate")
	some v in _get(cert, "minimum_protocol_version")
	lower(sprintf("%v", [v])) in modern_tls_versions
}

minimum_tls_version_modern if {
	count(distributions) > 0
	count([r |
		some r in distributions
		not _modern_tls(r)
	]) == 0
}

_plaintext_origin(r) if {
	some origin in _blocks(_after(r), "origin")
	some cfg in _blocks(origin, "custom_origin_config")
	some policy in _get(cfg, "origin_protocol_policy")
	lower(sprintf("%v", [policy])) in {"http-only", "match-viewer"}
}

origin_connections_encrypted if {
	count(distributions) > 0
	count([r |
		some r in distributions
		_plaintext_origin(r)
	]) == 0
}

valid if {
	has_distribution
	viewer_protocol_enforces_https
	minimum_tls_version_modern
	origin_connections_encrypted
}

score := s if {
	points := [
		{"check": "has_distribution", "weight": 15, "passed": has_distribution},
		{"check": "viewer_protocol_enforces_https", "weight": 35, "passed": viewer_protocol_enforces_https},
		{"check": "minimum_tls_version_modern", "weight": 25, "passed": minimum_tls_version_modern},
		{"check": "origin_connections_encrypted", "weight": 25, "passed": origin_connections_encrypted},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_distribution", "passed": has_distribution, "severity": "high", "message": "At least one aws_cloudfront_distribution must be defined (HC.20)", "control": "HC.20"},
		{"check": "viewer_protocol_enforces_https", "passed": viewer_protocol_enforces_https, "severity": "high", "message": "Every cache behaviour must set viewer_protocol_policy to \"redirect-to-https\" or \"https-only\" (HC.20)", "control": "HC.20"},
		{"check": "minimum_tls_version_modern", "passed": minimum_tls_version_modern, "severity": "medium", "message": "viewer_certificate.minimum_protocol_version must require TLS 1.2 or newer; the CloudFront default certificate negotiates down to TLS 1.0 (HC.20)", "control": "HC.20"},
		{"check": "origin_connections_encrypted", "passed": origin_connections_encrypted, "severity": "high", "message": "Custom origins must use origin_protocol_policy = \"https-only\"; http-only and match-viewer send origin traffic in the clear (HC.20)", "control": "HC.20"},
	]

	some c in all
	not c.passed
]
