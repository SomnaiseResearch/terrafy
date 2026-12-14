package hc_28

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

_refs(v, t) := {m[1] |
	some m in regex.find_all_string_submatch_n(
		sprintf(`%s\.([A-Za-z0-9_-]+)`, [t]),
		sprintf("%v", [v]),
		-1,
	)
}

queues := [r |
	some r in input.resource_changes
	r.type == "aws_sqs_queue"
]

dead_letter_targets := {n |
	some q in queues
	some policy in _attr(q, "redrive_policy")
	some n in _refs(policy, "aws_sqs_queue")
}

primary_queues := [q |
	some q in queues
	not q.name in dead_letter_targets
]

default has_sqs_queue := false

default queues_encrypted := false

default queues_use_customer_managed_key := false

default dead_letter_queue_configured := false

has_sqs_queue if {
	count(queues) > 0
}

_kms_set(r) if {
	some v in _attr(r, "kms_master_key_id")
	v != null
	v != ""
}

_managed_sse(r) if {
	some v in _attr(r, "sqs_managed_sse_enabled")
	v == true
}

_encrypted(r) if {
	_kms_set(r)
}

_encrypted(r) if {
	_managed_sse(r)
}

queues_encrypted if {
	count(queues) > 0
	count([r |
		some r in queues
		not _encrypted(r)
	]) == 0
}

queues_use_customer_managed_key if {
	count(queues) > 0
	count([r |
		some r in queues
		not _kms_set(r)
	]) == 0
}

_has_redrive(r) if {
	some v in _attr(r, "redrive_policy")
	v != null
	v != ""
}

dead_letter_queue_configured if {
	count(queues) > 0
	count([r |
		some r in primary_queues
		not _has_redrive(r)
	]) == 0
}

valid if {
	has_sqs_queue
	queues_encrypted
	queues_use_customer_managed_key
	dead_letter_queue_configured
}

score := s if {
	points := [
		{"check": "has_sqs_queue", "weight": 20, "passed": has_sqs_queue},
		{"check": "queues_encrypted", "weight": 40, "passed": queues_encrypted},
		{"check": "queues_use_customer_managed_key", "weight": 20, "passed": queues_use_customer_managed_key},
		{"check": "dead_letter_queue_configured", "weight": 20, "passed": dead_letter_queue_configured},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_sqs_queue", "passed": has_sqs_queue, "severity": "medium", "message": "At least one aws_sqs_queue must be defined (HC.28)", "control": "HC.28"},
		{"check": "queues_encrypted", "passed": queues_encrypted, "severity": "medium", "message": "Every SQS queue must enable server side encryption through kms_master_key_id or sqs_managed_sse_enabled (HC.28)", "control": "HC.28"},
		{"check": "queues_use_customer_managed_key", "passed": queues_use_customer_managed_key, "severity": "low", "message": "SQS queues should set kms_master_key_id rather than relying on the SQS owned key (HC.28)", "control": "HC.28"},
		{"check": "dead_letter_queue_configured", "passed": dead_letter_queue_configured, "severity": "low", "message": "Application queues must declare a redrive_policy so repeatedly failing messages move to a dead letter queue (HC.28)", "control": "HC.28"},
	]

	some c in all
	not c.passed
]
