package terrafy.rules.secrets

import data.terrafy.lib
import rego.v1

# Secrets in code: every clone of the repository, every CI log of a plan and
# the state can read them, and the history keeps them after a fix. A known
# string value of a secret argument means a literal or a variable default.

secret_names := {
	"password", "master_password", "admin_password", "administrator_login_password", "root_password",
	"master_user_password", "client_secret", "secret_key", "access_key", "secret", "token", "auth_token",
	"api_key", "private_key", "sas_token", "shared_key", "primary_access_key", "secret_string",
	"db_password", "sql_password", "secret_data", "client_certificate_password",
}

secret_name(k) if k in secret_names

secret_name(k) if endswith(k, "_password")

secret_name(k) if endswith(k, "_secret")

secret_name(k) if endswith(k, "_api_key")

# Arguments that hold a secret only on some types.
typed_secret := {
	"azurerm_key_vault_secret": "value",
	"aws_ssm_parameter": "value",
}

hardcoded(v) if {
	is_string(v)
	count(trim_space(v)) > 0
}

fix_secret := "Do not keep secrets in code: generate them (random_password, or manage_master_user_password = true for RDS), read them from a secret store (aws_secretsmanager_secret_version, azurerm_key_vault_secret, google_secret_manager_secret_version), or pass them as sensitive variables without a default (TF_VAR_...). Rotate this one: it stays in the repository history."

# A state holds every value, generated or typed in: whether a secret was a
# literal shows only in the code. Secrets in the state are tf_state
# op=secrets' business.
literal_values if input.source != "state"

findings contains f if {
	literal_values
	some r in input.resources
	r.mode == "managed"
	walk(r.values, [path, v])
	count(path) > 0
	k := path[count(path) - 1]
	is_string(k)
	secret_name(k)
	hardcoded(v)
	f := lib.finding("TFY-GEN-001", r, "high", "baseline", sprintf("Secret in code: %s is a literal value", [concat(".", [sprintf("%v", [p]) | some p in path; is_string(p)])]), fix_secret)
}

findings contains f if {
	literal_values
	some r in input.resources
	r.mode == "managed"
	k := typed_secret[r.type]
	hardcoded(r.values[k])
	not plain_parameter(r)
	f := lib.finding("TFY-GEN-001", r, "high", "baseline", sprintf("Secret in code: %s is a literal value", [k]), fix_secret)
}

# An SSM parameter is a secret only as a SecureString.
plain_parameter(r) if {
	r.type == "aws_ssm_parameter"
	object.get(r.values, "type", "") != "SecureString"
}

provider_secrets := {"access_key", "secret_key", "token", "client_secret", "client_certificate_password", "access_token", "password"}

findings contains f if {
	some p in input.providers
	some k, v in p.values
	provider_cred(k, v)
	f := {
		"id": "TFY-GEN-002",
		"address": p.address,
		"type": "provider",
		"file": p.file,
		"line": p.line,
		"severity": "critical",
		"profile": "baseline",
		"title": sprintf("Credentials in code: the %s provider sets %s", [p.name, k]),
		"fix": "Remove credentials from provider blocks; let the provider read them from the environment, a profile, a role or workload identity. Rotate them: they stay in the repository history.",
	}
}

provider_cred(k, v) if {
	k in provider_secrets
	hardcoded(v)
}

# google: credentials is a file path or the key JSON itself.
provider_cred(k, v) if {
	k == "credentials"
	is_string(v)
	contains(v, "private_key")
}
