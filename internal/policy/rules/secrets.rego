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

# Boot scripts: user_data, custom_data and startup scripts are code too. The
# state and the plan hold them in plain text, and they can be read on the
# instance. A password the script assigns (DB_PASSWORD=..., password: ...,
# --password ...) is a secret in code. Titles name the variable, never the
# value.

boot_script_args := {"user_data", "user_data_base64", "custom_data", "metadata_startup_script"}

# Google Cloud also takes them as metadata keys.
boot_script_metadata := {"startup-script", "user-data", "windows-startup-script-ps1", "windows-startup-script-cmd"}

boot_script(path) if path[count(path) - 1] in boot_script_args

boot_script(path) if {
	count(path) > 1
	path[count(path) - 2] == "metadata"
	path[count(path) - 1] in boot_script_metadata
}

fix_boot_secret := "Do not write secrets into boot scripts: the state and the plan hold user_data, custom_data and startup scripts in plain text, and they can be read on the instance (AWS and Google Cloud serve them through the instance metadata). Let the script fetch the secret at boot with the instance's role or identity (aws secretsmanager get-secret-value, aws ssm get-parameter --with-decryption, az keyvault secret show, gcloud secrets versions access), or generate it on the instance. Rotate this one: it stays in the repository history."

boot_secret_title(where, names) := sprintf("Secret in code: the boot script in %s assigns a literal value to %s", [where, concat(", ", sort(names))])

# A known script, also one inside a nested block or the metadata map.
findings contains f if {
	literal_values
	some r in input.resources
	r.mode == "managed"
	walk(r.values, [path, v])
	count(path) > 0
	is_string(v)
	boot_script(path)
	names := boot_secrets(v)
	count(names) > 0
	where := concat(".", [sprintf("%v", [p]) | some p in path; is_string(p)])
	f := lib.finding("TFY-GEN-003", r, "high", "baseline", boot_secret_title(where, names), fix_boot_secret)
}

# A script that is not known statically, such as base64encode(<<-EOT ...):
# its source text still shows the literal assignments, and interpolations
# such as ${var.x} are not literals.
findings contains f if {
	literal_values
	some r in input.resources
	r.mode == "managed"
	some key, text in object.get(r, "source", {})
	parts := split(key, ".")
	parts[count(parts) - 1] in boot_script_args
	names := boot_secrets(text)
	count(names) > 0
	f := lib.finding("TFY-GEN-003", r, "high", "baseline", boot_secret_title(key, names), fix_boot_secret)
}

# custom_data, user_data_base64 and launch templates take the script in
# base64.
boot_texts(v) := {v, d} if {
	base64.is_valid(v)
	d := base64.decode(v)
} else := {v}

# A name that holds a secret ends with one of these words; the value comes
# after =, : or a space (flags). The name group stops at the word, so the
# text after it must be the separator. The character right after an
# unquoted value tells a call, an index or an argument list apart
# (password=os.getenv("X"), password: dbPassword,).
boot_secret_word := `(?:password|passwd|pass|secret|token|api[_-]?key|secret[_-]?key|secret[_-]?access[_-]?key)`

boot_value := `("[^"\n]*"|'[^'\n]*'|[^\s"'=;&|()<>,{}\[\]\\][^\s"';&|()<>,{}\[\]\\]*)([(\[,)}]?)`

boot_patterns := [
	# NAME=value: shell, env files, docker -e, systemd, ini and toml. A
	# leading $ marks a PowerShell variable.
	concat("", [`(?i)(?:^|[^A-Za-z0-9_.$-])(\$?)((?:[A-Za-z0-9_][A-Za-z0-9_.-]*?)?`, boot_secret_word, `)[ \t]*=[ \t]*`, boot_value]),
	# name: value in YAML (cloud-init, compose files) and JSON.
	concat("", [`(?i)(?:^[ \t]*(?:-[ \t]+)?["']?|[{,][ \t]*["'])()((?:[A-Za-z0-9_][A-Za-z0-9_.-]*?)?`, boot_secret_word, `)["']?[ \t]*:[ \t]*`, boot_value]),
	# --password value and --password=value.
	concat("", [`(?i)(?:^|[\s"'])--()((?:[A-Za-z0-9][A-Za-z0-9-]*?)?`, boot_secret_word, `)(?:=|[ \t]+)`, boot_value]),
]

# boot_secrets returns the names a script assigns a literal secret to.
# Comment lines are skipped: they hold examples.
boot_secrets(text) := {name |
	some t in boot_texts(text)
	some line in split(t, "\n")
	not regex.match(`(?i)^\s*(#|//|::|rem\s)`, line)
	some p in boot_patterns
	some m in regex.find_all_string_submatch_n(p, line, -1)
	name := m[2]
	boot_secret_name(lower(replace(replace(name, "-", "_"), ".", "_")))
	boot_literal(m[1], m[3], m[4])
}

boot_secret_name(n) if n in {"password", "passwd", "pass", "secret", "token", "apikey", "api_key", "secret_key"}

boot_secret_name(n) if {
	some suffix in {"password", "passwd", "_pass", "_secret", "_token", "_apikey", "_api_key", "_secret_key", "_secret_access_key"}
	endswith(n, suffix)
}

# A quoted value is a literal unless it expands something.
boot_literal(_, raw, _) if {
	boot_quoted(raw)
	boot_literal_text(substring(raw, 1, count(raw) - 2))
}

# An unquoted value counts in shell, env, ini and YAML text, but not after a
# PowerShell variable ($Password = Get-SSMParameterValue ...) and not when
# it is code: a call, an index, an argument, a dotted name
# (process.env.DB_PASSWORD) or a constant (password: DB_PASS).
boot_literal("", raw, next) if {
	not boot_quoted(raw)
	next == ""
	boot_literal_text(raw)
	not regex.match(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)+$|^[A-Z][A-Z0-9]*_[A-Z0-9_]*$`, raw)
}

boot_quoted(raw) if regex.match(`^("[^"]*"|'[^']*')$`, raw)

# Not a literal: empty values, shell and template expansions ($X, ${...},
# $(...), backticks, {{...}}, %{...}), placeholders (<PASSWORD>, ***, xxx,
# ...), YAML blocks and tags, flags, paths, booleans, references to secret
# stores (ARNs, ssm:, vault:, Secret Manager and Key Vault names) and
# Terraform references or function calls in source text.
boot_not_literal := concat("", ["(?i)(?:", concat("|", [
	`^$`,
	"^[$\\x60<>{\\[(!&*|\\\\/~@%-]",
	`^\.{1,2}/`,
	`^(arn|ssm|secretsmanager|vault|kms|file|https?|s3|gs):`,
	`^(var|local|module|data|each|count|path|self|terraform)\.`,
	`^[a-z][a-z0-9]*_[a-z0-9_]*\.[a-z0-9_]`,
	`^[a-z_][a-z0-9_.]*\(`,
	`^(true|false|yes|no|on|off|null|none|nil|undef)$`,
	`^(x+|\.+)$`,
	`\$`,
	`\{\{`,
	`%\{`,
	`/secrets/`,
	`\.vault\.azure\.net`,
]), ")"])

boot_literal_text(v) if not regex.match(boot_not_literal, v)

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
