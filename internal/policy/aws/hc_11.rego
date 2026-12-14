package hc_11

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

domains := [r |
	some r in input.resource_changes
	r.type in {"aws_opensearch_domain", "aws_elasticsearch_domain"}
]

default has_opensearch_domain := false

default encryption_at_rest_enabled := false

default node_to_node_encryption_enabled := false

default https_enforced := false

default deployed_inside_vpc := false

has_opensearch_domain if {
	count(domains) > 0
}

_block_flag(r, block, key) if {
	some b in _blocks(_after(r), block)
	some v in _get(b, key)
	v == true
}

encryption_at_rest_enabled if {
	count(domains) > 0
	count([r |
		some r in domains
		not _block_flag(r, "encrypt_at_rest", "enabled")
	]) == 0
}

node_to_node_encryption_enabled if {
	count(domains) > 0
	count([r |
		some r in domains
		not _block_flag(r, "node_to_node_encryption", "enabled")
	]) == 0
}

https_enforced if {
	count(domains) > 0
	count([r |
		some r in domains
		not _block_flag(r, "domain_endpoint_options", "enforce_https")
	]) == 0
}

_in_vpc(r) if {
	some b in _blocks(_after(r), "vpc_options")
	some v in _get(b, "subnet_ids")
	v != null
	v != ""
}

deployed_inside_vpc if {
	count(domains) > 0
	count([r |
		some r in domains
		not _in_vpc(r)
	]) == 0
}

valid if {
	has_opensearch_domain
	encryption_at_rest_enabled
	node_to_node_encryption_enabled
	https_enforced
	deployed_inside_vpc
}

score := s if {
	points := [
		{"check": "has_opensearch_domain", "weight": 15, "passed": has_opensearch_domain},
		{"check": "encryption_at_rest_enabled", "weight": 25, "passed": encryption_at_rest_enabled},
		{"check": "node_to_node_encryption_enabled", "weight": 20, "passed": node_to_node_encryption_enabled},
		{"check": "https_enforced", "weight": 20, "passed": https_enforced},
		{"check": "deployed_inside_vpc", "weight": 20, "passed": deployed_inside_vpc},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_opensearch_domain", "passed": has_opensearch_domain, "severity": "high", "message": "At least one OpenSearch domain must be defined (HC.11)", "control": "HC.11"},
		{"check": "encryption_at_rest_enabled", "passed": encryption_at_rest_enabled, "severity": "high", "message": "Every OpenSearch domain must enable encrypt_at_rest (HC.11)", "control": "HC.11"},
		{"check": "node_to_node_encryption_enabled", "passed": node_to_node_encryption_enabled, "severity": "high", "message": "Every OpenSearch domain must enable node_to_node_encryption (HC.11)", "control": "HC.11"},
		{"check": "https_enforced", "passed": https_enforced, "severity": "high", "message": "Every OpenSearch domain must set domain_endpoint_options.enforce_https = true (HC.11)", "control": "HC.11"},
		{"check": "deployed_inside_vpc", "passed": deployed_inside_vpc, "severity": "critical", "message": "Every OpenSearch domain must declare vpc_options with subnet_ids; without it the domain gets a public endpoint (HC.11)", "control": "HC.11"},
	]

	some c in all
	not c.passed
]
