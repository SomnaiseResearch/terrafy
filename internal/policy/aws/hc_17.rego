package hc_17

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

repositories := [r |
	some r in input.resource_changes
	r.type == "aws_ecr_repository"
]

default has_ecr_repository := false

default image_scanning_enabled := false

default tags_are_immutable := false

default repository_encrypted_with_kms := false

has_ecr_repository if {
	count(repositories) > 0
}

_scan_on_push(r) if {
	some cfg in _blocks(_after(r), "image_scanning_configuration")
	some v in _get(cfg, "scan_on_push")
	v == true
}

image_scanning_enabled if {
	count(repositories) > 0
	count([r |
		some r in repositories
		not _scan_on_push(r)
	]) == 0
}

_immutable(r) if {
	some v in _attr(r, "image_tag_mutability")
	upper(sprintf("%v", [v])) == "IMMUTABLE"
}

tags_are_immutable if {
	count(repositories) > 0
	count([r |
		some r in repositories
		not _immutable(r)
	]) == 0
}

_kms_encrypted(r) if {
	some cfg in _blocks(_after(r), "encryption_configuration")
	some v in _get(cfg, "encryption_type")
	upper(sprintf("%v", [v])) == "KMS"
}

repository_encrypted_with_kms if {
	count(repositories) > 0
	count([r |
		some r in repositories
		not _kms_encrypted(r)
	]) == 0
}

valid if {
	has_ecr_repository
	image_scanning_enabled
	tags_are_immutable
	repository_encrypted_with_kms
}

score := s if {
	points := [
		{"check": "has_ecr_repository", "weight": 20, "passed": has_ecr_repository},
		{"check": "image_scanning_enabled", "weight": 35, "passed": image_scanning_enabled},
		{"check": "tags_are_immutable", "weight": 30, "passed": tags_are_immutable},
		{"check": "repository_encrypted_with_kms", "weight": 15, "passed": repository_encrypted_with_kms},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_ecr_repository", "passed": has_ecr_repository, "severity": "medium", "message": "At least one aws_ecr_repository must be defined (HC.17)", "control": "HC.17"},
		{"check": "image_scanning_enabled", "passed": image_scanning_enabled, "severity": "medium", "message": "Every ECR repository must set image_scanning_configuration.scan_on_push = true (HC.17)", "control": "HC.17"},
		{"check": "tags_are_immutable", "passed": tags_are_immutable, "severity": "medium", "message": "Every ECR repository must set image_tag_mutability = \"IMMUTABLE\" so a reviewed tag cannot be repointed (HC.17)", "control": "HC.17"},
		{"check": "repository_encrypted_with_kms", "passed": repository_encrypted_with_kms, "severity": "low", "message": "Every ECR repository should declare encryption_configuration with encryption_type = \"KMS\" (HC.17)", "control": "HC.17"},
	]

	some c in all
	not c.passed
]
