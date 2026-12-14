package cis_4_3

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

recorders := [r |
	some r in input.resource_changes
	r.type == "aws_config_configuration_recorder"
]

recorder_statuses := [r |
	some r in input.resource_changes
	r.type == "aws_config_configuration_recorder_status"
]

delivery_channels := [r |
	some r in input.resource_changes
	r.type == "aws_config_delivery_channel"
]

default has_configuration_recorder := false

default records_all_supported_resources := false

default includes_global_resource_types := false

default has_delivery_channel := false

default recorder_is_enabled := false

has_configuration_recorder if {
	count(recorders) > 0
}

has_delivery_channel if {
	count(delivery_channels) > 0
}

_recording_flag(r, key) if {
	some g in _blocks(_after(r), "recording_group")
	some v in _l(object.get(g, key, null))
	v == true
}

records_all_supported_resources if {
	count(recorders) > 0
	count([r |
		some r in recorders
		not _recording_flag(r, "all_supported")
	]) == 0
}

includes_global_resource_types if {
	count(recorders) > 0
	count([r |
		some r in recorders
		not _recording_flag(r, "include_global_resource_types")
	]) == 0
}

recorder_is_enabled if {
	some r in recorder_statuses
	some v in _attr(r, "is_enabled")
	v == true
}

valid if {
	has_configuration_recorder
	records_all_supported_resources
	includes_global_resource_types
	has_delivery_channel
	recorder_is_enabled
}

score := s if {
	points := [
		{"check": "has_configuration_recorder", "weight": 20, "passed": has_configuration_recorder},
		{"check": "records_all_supported_resources", "weight": 30, "passed": records_all_supported_resources},
		{"check": "includes_global_resource_types", "weight": 20, "passed": includes_global_resource_types},
		{"check": "has_delivery_channel", "weight": 15, "passed": has_delivery_channel},
		{"check": "recorder_is_enabled", "weight": 15, "passed": recorder_is_enabled},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_configuration_recorder", "passed": has_configuration_recorder, "severity": "high", "message": "An aws_config_configuration_recorder resource must be defined (CIS 4.3)", "control": "4.3"},
		{"check": "records_all_supported_resources", "passed": records_all_supported_resources, "severity": "high", "message": "recording_group.all_supported must be true so every supported resource type is recorded (CIS 4.3)", "control": "4.3"},
		{"check": "includes_global_resource_types", "passed": includes_global_resource_types, "severity": "medium", "message": "recording_group.include_global_resource_types must be true so IAM and other global resources are recorded (CIS 4.3)", "control": "4.3"},
		{"check": "has_delivery_channel", "passed": has_delivery_channel, "severity": "high", "message": "An aws_config_delivery_channel resource must be defined to deliver configuration snapshots (CIS 4.3)", "control": "4.3"},
		{"check": "recorder_is_enabled", "passed": recorder_is_enabled, "severity": "high", "message": "An aws_config_configuration_recorder_status resource with is_enabled = true must start the recorder (CIS 4.3)", "control": "4.3"},
	]

	some c in all
	not c.passed
]
