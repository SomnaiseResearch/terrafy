package hc_27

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

topics := [r |
	some r in input.resource_changes
	r.type == "aws_sns_topic"
]

default has_sns_topic := false

default topics_encrypted_with_kms := false

default topics_use_customer_managed_key := false

has_sns_topic if {
	count(topics) > 0
}

_kms_set(r) if {
	some v in _attr(r, "kms_master_key_id")
	v != null
	v != ""
}

topics_encrypted_with_kms if {
	count(topics) > 0
	count([r |
		some r in topics
		not _kms_set(r)
	]) == 0
}

_aws_managed_key(r) if {
	some v in _attr(r, "kms_master_key_id")
	contains(lower(sprintf("%v", [v])), "alias/aws/")
}

topics_use_customer_managed_key if {
	count(topics) > 0
	count([r |
		some r in topics
		_aws_managed_key(r)
	]) == 0
}

valid if {
	has_sns_topic
	topics_encrypted_with_kms
	topics_use_customer_managed_key
}

score := s if {
	points := [
		{"check": "has_sns_topic", "weight": 25, "passed": has_sns_topic},
		{"check": "topics_encrypted_with_kms", "weight": 45, "passed": topics_encrypted_with_kms},
		{"check": "topics_use_customer_managed_key", "weight": 30, "passed": topics_use_customer_managed_key},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_sns_topic", "passed": has_sns_topic, "severity": "medium", "message": "At least one aws_sns_topic must be defined (HC.27)", "control": "HC.27"},
		{"check": "topics_encrypted_with_kms", "passed": topics_encrypted_with_kms, "severity": "medium", "message": "Every SNS topic must set kms_master_key_id; without it messages are stored unencrypted (HC.27)", "control": "HC.27"},
		{"check": "topics_use_customer_managed_key", "passed": topics_use_customer_managed_key, "severity": "low", "message": "SNS topics should use a customer managed key rather than the AWS managed alias/aws/sns key (HC.27)", "control": "HC.27"},
	]

	some c in all
	not c.passed
]
