package hc_25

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

all_certificates := [r |
	some r in input.resource_changes
	r.type == "aws_acm_certificate"
]

_is_imported(r) if {
	count(_attr(r, "certificate_body")) > 0
}

requested_certificates := [r |
	some r in all_certificates
	not _is_imported(r)
]

validations := [r |
	some r in input.resource_changes
	r.type == "aws_acm_certificate_validation"
]

default has_certificate := false

default dns_validation_used := false

default validation_resource_present := false

has_certificate if {
	count(all_certificates) > 0
}

_dns_validated(r) if {
	some v in _attr(r, "validation_method")
	upper(sprintf("%v", [v])) == "DNS"
}

dns_validation_used if {
	count(all_certificates) > 0
	count([r |
		some r in requested_certificates
		not _dns_validated(r)
	]) == 0
}

validation_resource_present if {
	count(requested_certificates) > 0
	count(validations) > 0
}

validation_resource_present if {
	count(all_certificates) > 0
	count(requested_certificates) == 0
}

valid if {
	has_certificate
	dns_validation_used
	validation_resource_present
}

score := s if {
	points := [
		{"check": "has_certificate", "weight": 30, "passed": has_certificate},
		{"check": "dns_validation_used", "weight": 40, "passed": dns_validation_used},
		{"check": "validation_resource_present", "weight": 30, "passed": validation_resource_present},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_certificate", "passed": has_certificate, "severity": "low", "message": "At least one aws_acm_certificate must be defined (HC.25)", "control": "HC.25"},
		{"check": "dns_validation_used", "passed": dns_validation_used, "severity": "low", "message": "Every requested certificate must set validation_method = \"DNS\"; EMAIL validation cannot be automated or renewed (HC.25)", "control": "HC.25"},
		{"check": "validation_resource_present", "passed": validation_resource_present, "severity": "low", "message": "An aws_acm_certificate_validation resource must wait for issuance before the certificate is attached (HC.25)", "control": "HC.25"},
	]

	some c in all
	not c.passed
]
