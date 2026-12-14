package cis_3_3_1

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

file_systems := [r |
	some r in input.resource_changes
	r.type == "aws_efs_file_system"
]

default has_efs_file_system := false

default file_systems_encrypted := false

has_efs_file_system if {
	count(file_systems) > 0
}

_encrypted(r) if {
	some v in _attr(r, "encrypted")
	v == true
}

file_systems_encrypted if {
	count(file_systems) > 0
	count([r |
		some r in file_systems
		not _encrypted(r)
	]) == 0
}

valid if {
	has_efs_file_system
	file_systems_encrypted
}

score := s if {
	points := [
		{"check": "has_efs_file_system", "weight": 25, "passed": has_efs_file_system},
		{"check": "file_systems_encrypted", "weight": 75, "passed": file_systems_encrypted},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_efs_file_system", "passed": has_efs_file_system, "severity": "high", "message": "At least one aws_efs_file_system must be defined (CIS 3.3.1)", "control": "3.3.1"},
		{"check": "file_systems_encrypted", "passed": file_systems_encrypted, "severity": "high", "message": "Every aws_efs_file_system must set encrypted = true (CIS 3.3.1)", "control": "3.3.1"},
	]

	some c in all
	not c.passed
]
