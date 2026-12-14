package hc_16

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

clusters := [r |
	some r in input.resource_changes
	r.type == "aws_eks_cluster"
]

required_log_types := {"audit", "authenticator"}

default has_eks_cluster := false

default secrets_encryption_enabled := false

default private_endpoint_enabled := false

default public_endpoint_restricted := false

default control_plane_logging_enabled := false

has_eks_cluster if {
	count(clusters) > 0
}

_secrets_encrypted(r) if {
	some cfg in _blocks(_after(r), "encryption_config")
	some resource in _get(cfg, "resources")
	lower(sprintf("%v", [resource])) == "secrets"
	some provider in _blocks(cfg, "provider")
	some key in _get(provider, "key_arn")
	key != ""
}

secrets_encryption_enabled if {
	count(clusters) > 0
	count([r |
		some r in clusters
		not _secrets_encrypted(r)
	]) == 0
}

_private_endpoint(r) if {
	some cfg in _blocks(_after(r), "vpc_config")
	some v in _get(cfg, "endpoint_private_access")
	v == true
}

private_endpoint_enabled if {
	count(clusters) > 0
	count([r |
		some r in clusters
		not _private_endpoint(r)
	]) == 0
}

_public_restricted(r) if {
	some cfg in _blocks(_after(r), "vpc_config")
	some v in _get(cfg, "endpoint_public_access")
	v == false
}

_public_restricted(r) if {
	some cfg in _blocks(_after(r), "vpc_config")
	cidrs := _get(cfg, "public_access_cidrs")
	count(cidrs) > 0
	count([c | some c in cidrs; sprintf("%v", [c]) == "0.0.0.0/0"]) == 0
}

public_endpoint_restricted if {
	count(clusters) > 0
	count([r |
		some r in clusters
		not _public_restricted(r)
	]) == 0
}

_logging_complete(r) if {
	declared := {lower(sprintf("%v", [t])) | some t in _attr(r, "enabled_cluster_log_types")}
	count(required_log_types - declared) == 0
}

control_plane_logging_enabled if {
	count(clusters) > 0
	count([r |
		some r in clusters
		not _logging_complete(r)
	]) == 0
}

valid if {
	has_eks_cluster
	secrets_encryption_enabled
	private_endpoint_enabled
	public_endpoint_restricted
	control_plane_logging_enabled
}

score := s if {
	points := [
		{"check": "has_eks_cluster", "weight": 10, "passed": has_eks_cluster},
		{"check": "secrets_encryption_enabled", "weight": 25, "passed": secrets_encryption_enabled},
		{"check": "private_endpoint_enabled", "weight": 20, "passed": private_endpoint_enabled},
		{"check": "public_endpoint_restricted", "weight": 25, "passed": public_endpoint_restricted},
		{"check": "control_plane_logging_enabled", "weight": 20, "passed": control_plane_logging_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_eks_cluster", "passed": has_eks_cluster, "severity": "high", "message": "At least one aws_eks_cluster must be defined (HC.16)", "control": "HC.16"},
		{"check": "secrets_encryption_enabled", "passed": secrets_encryption_enabled, "severity": "high", "message": "Every EKS cluster must declare encryption_config covering \"secrets\" with a KMS key_arn (HC.16)", "control": "HC.16"},
		{"check": "private_endpoint_enabled", "passed": private_endpoint_enabled, "severity": "high", "message": "Every EKS cluster must set vpc_config.endpoint_private_access = true (HC.16)", "control": "HC.16"},
		{"check": "public_endpoint_restricted", "passed": public_endpoint_restricted, "severity": "critical", "message": "The EKS public API endpoint must be disabled or limited to specific public_access_cidrs, never 0.0.0.0/0 (HC.16)", "control": "HC.16"},
		{"check": "control_plane_logging_enabled", "passed": control_plane_logging_enabled, "severity": "medium", "message": "Every EKS cluster must enable at least the audit and authenticator control plane log types (HC.16)", "control": "HC.16"},
	]

	some c in all
	not c.passed
]
