package hc_14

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

functions := [r |
	some r in input.resource_changes
	r.type == "aws_lambda_function"
]

functions_with_environment := [r |
	some r in functions
	some env in _blocks(_after(r), "environment")
	count(object.get(env, "variables", {})) > 0
]

default has_lambda_function := false

default functions_deployed_in_vpc := false

default tracing_enabled := false

default environment_variables_encrypted := false

has_lambda_function if {
	count(functions) > 0
}

_in_vpc(r) if {
	some cfg in _blocks(_after(r), "vpc_config")
	some v in _get(cfg, "subnet_ids")
	v != null
	v != ""
}

functions_deployed_in_vpc if {
	count(functions) > 0
	count([r |
		some r in functions
		not _in_vpc(r)
	]) == 0
}

_tracing_active(r) if {
	some cfg in _blocks(_after(r), "tracing_config")
	some mode in _get(cfg, "mode")
	lower(sprintf("%v", [mode])) == "active"
}

tracing_enabled if {
	count(functions) > 0
	count([r |
		some r in functions
		not _tracing_active(r)
	]) == 0
}

_env_encrypted(r) if {
	some v in _attr(r, "kms_key_arn")
	v != null
	v != ""
}

environment_variables_encrypted if {
	count(functions) > 0
	count([r |
		some r in functions_with_environment
		not _env_encrypted(r)
	]) == 0
}

valid if {
	has_lambda_function
	functions_deployed_in_vpc
	tracing_enabled
	environment_variables_encrypted
}

score := s if {
	points := [
		{"check": "has_lambda_function", "weight": 20, "passed": has_lambda_function},
		{"check": "functions_deployed_in_vpc", "weight": 25, "passed": functions_deployed_in_vpc},
		{"check": "tracing_enabled", "weight": 20, "passed": tracing_enabled},
		{"check": "environment_variables_encrypted", "weight": 35, "passed": environment_variables_encrypted},
	]

	s := sum([p.weight | some p in points; p.passed])
}

violations := [c |
	all := [
		{"check": "has_lambda_function", "passed": has_lambda_function, "severity": "medium", "message": "At least one aws_lambda_function must be defined (HC.14)", "control": "HC.14"},
		{"check": "functions_deployed_in_vpc", "passed": functions_deployed_in_vpc, "severity": "medium", "message": "Every Lambda function must declare vpc_config with subnet_ids so its network path is controlled (HC.14)", "control": "HC.14"},
		{"check": "tracing_enabled", "passed": tracing_enabled, "severity": "low", "message": "Every Lambda function must set tracing_config mode to \"Active\" (HC.14)", "control": "HC.14"},
		{"check": "environment_variables_encrypted", "passed": environment_variables_encrypted, "severity": "high", "message": "Lambda functions that declare environment variables must set kms_key_arn; otherwise the values are readable through GetFunctionConfiguration (HC.14)", "control": "HC.14"},
	]

	some c in all
	not c.passed
]
