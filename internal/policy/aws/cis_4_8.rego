package cis_4_8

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

_values(o, k) := [sprintf("%v", [v]) |
	some v in _l(object.get(o, k, null))
]

trails := [r |
	some r in input.resource_changes
	r.type == "aws_cloudtrail"
]

_s3_event_selectors := [sel |
	some t in trails
	some sel in _blocks(_after(t), "event_selector")
	some dr in _blocks(sel, "data_resource")
	some ty in _values(dr, "type")
	upper(ty) == "AWS::S3::OBJECT"
]

_s3_advanced_selectors := [sel |
	some t in trails
	some sel in _blocks(_after(t), "advanced_event_selector")
	some fs in _blocks(sel, "field_selector")
	some field in _values(fs, "field")
	lower(field) == "resources.type"
	some match in _values(fs, "equals")
	upper(match) == "AWS::S3::OBJECT"
]

default has_cloudtrail := false

default s3_data_events_selected := false

default write_events_logged := false

has_cloudtrail if {
	count(trails) > 0
}

s3_data_events_selected if {
	count(_s3_event_selectors) + count(_s3_advanced_selectors) > 0
}

_selector_covers_writes(sel) if {
	count(_values(sel, "read_write_type")) == 0
}

_selector_covers_writes(sel) if {
	some v in _values(sel, "read_write_type")
	lower(v) in {"all", "writeonly"}
}

write_events_logged if {
	some sel in _s3_event_selectors
	_selector_covers_writes(sel)
}

_advanced_read_only(sel) if {
	some fs in _blocks(sel, "field_selector")
	some field in _values(fs, "field")
	lower(field) == "readonly"
	some match in _values(fs, "equals")
	lower(match) == "true"
}

write_events_logged if {
	some sel in _s3_advanced_selectors
	not _advanced_read_only(sel)
}

valid if {
	has_cloudtrail
	s3_data_events_selected
	write_events_logged
}

score := s if {
	points := [
		{"check": "has_cloudtrail", "weight": 20, "passed": has_cloudtrail},
		{"check": "s3_data_events_selected", "weight": 40, "passed": s3_data_events_selected},
		{"check": "write_events_logged", "weight": 40, "passed": write_events_logged},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_cloudtrail", "passed": has_cloudtrail, "severity": "medium", "message": "An aws_cloudtrail resource must be defined (CIS 4.8)", "control": "4.8"},
		{"check": "s3_data_events_selected", "passed": s3_data_events_selected, "severity": "medium", "message": "A trail must select S3 object data events via event_selector or advanced_event_selector (CIS 4.8)", "control": "4.8"},
		{"check": "write_events_logged", "passed": write_events_logged, "severity": "medium", "message": "The S3 data event selector must cover write operations (read_write_type WriteOnly or All) (CIS 4.8)", "control": "4.8"},
	]

	some c in all
	not c.passed
]
