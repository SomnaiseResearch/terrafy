package cis_6_1_1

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

_encrypted_flag(o) if {
	some v in _l(object.get(o, "encrypted", null))
	v == true
}

ebs_volumes := [r |
	some r in input.resource_changes
	r.type == "aws_ebs_volume"
]

instances := [r |
	some r in input.resource_changes
	r.type == "aws_instance"
]

launch_templates := [r |
	some r in input.resource_changes
	r.type == "aws_launch_template"
]

default_encryption := [r |
	some r in input.resource_changes
	r.type == "aws_ebs_encryption_by_default"
]

instance_block_devices := [dev |
	some r in instances
	some key in ["root_block_device", "ebs_block_device"]
	some dev in _blocks(_after(r), key)
]

template_block_devices := [ebs |
	some r in launch_templates
	some mapping in _blocks(_after(r), "block_device_mappings")
	some ebs in _blocks(mapping, "ebs")
]

default has_ebs_storage := false

default declared_volumes_encrypted := false

default account_default_encryption_enabled := false

has_ebs_storage if {
	(count(ebs_volumes) + count(instances)) + count(launch_templates) > 0
}

declared_volumes_encrypted if {
	has_ebs_storage
	count([r | some r in ebs_volumes; not _encrypted_flag(_after(r))]) == 0
	count([d | some d in instance_block_devices; not _encrypted_flag(d)]) == 0
	count([d | some d in template_block_devices; not _encrypted_flag(d)]) == 0
}

account_default_encryption_enabled if {
	some r in default_encryption
	some v in _attr(r, "enabled")
	v == true
}

valid if {
	has_ebs_storage
	declared_volumes_encrypted
	account_default_encryption_enabled
}

score := s if {
	points := [
		{"check": "has_ebs_storage", "weight": 20, "passed": has_ebs_storage},
		{"check": "declared_volumes_encrypted", "weight": 50, "passed": declared_volumes_encrypted},
		{"check": "account_default_encryption_enabled", "weight": 30, "passed": account_default_encryption_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_ebs_storage", "passed": has_ebs_storage, "severity": "high", "message": "At least one aws_ebs_volume, aws_instance or aws_launch_template must be defined (CIS 6.1.1)", "control": "6.1.1"},
		{"check": "declared_volumes_encrypted", "passed": declared_volumes_encrypted, "severity": "high", "message": "Every EBS volume and block device must set encrypted = true (CIS 6.1.1)", "control": "6.1.1"},
		{"check": "account_default_encryption_enabled", "passed": account_default_encryption_enabled, "severity": "medium", "message": "aws_ebs_encryption_by_default with enabled = true must cover volumes created without an explicit encryption flag (CIS 6.1.1)", "control": "6.1.1"},
	]

	some c in all
	not c.passed
]
