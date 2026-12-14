package terrafy.rules.gcp

import data.terrafy.lib
import rego.v1

public_member(m) if m in {"allUsers", "allAuthenticatedUsers"}

default_sa(email) if email == ""

default_sa(email) if endswith(email, "-compute@developer.gserviceaccount.com")

findings contains f if {
	some r in lib.resources("google_storage_bucket")
	not lib.unknown(r, "uniform_bucket_level_access")
	lib.val(r, "uniform_bucket_level_access", false) == false
	f := lib.finding("TFY-GCP-001", r, "medium", "baseline", "Bucket does not use uniform bucket-level access", "Set uniform_bucket_level_access = true so access is controlled only by IAM.")
}

findings contains f if {
	some r in lib.resources("google_storage_bucket")
	not lib.unknown(r, "public_access_prevention")
	lib.val(r, "public_access_prevention", "inherited") != "enforced"
	f := lib.finding("TFY-GCP-002", r, "low", "cis", "Bucket does not enforce public access prevention", "Set public_access_prevention = \"enforced\" unless the bucket must be public.")
}

findings contains f if {
	some t in ["google_storage_bucket_iam_member", "google_bigquery_dataset_iam_member", "google_project_iam_member"]
	some r in lib.resources(t)
	public_member(lib.val(r, "member", ""))
	f := lib.finding("TFY-GCP-003", r, "high", "baseline", "Resource is granted to allUsers or allAuthenticatedUsers", "Grant roles to specific principals; public access needs an explicit decision by the user.")
}

findings contains f if {
	some t in ["google_storage_bucket_iam_binding", "google_bigquery_dataset_iam_binding"]
	some r in lib.resources(t)
	some m in lib.val(r, "members", [])
	public_member(m)
	f := lib.finding("TFY-GCP-003", r, "high", "baseline", "Resource is granted to allUsers or allAuthenticatedUsers", "Grant roles to specific principals; public access needs an explicit decision by the user.")
}

findings contains f if {
	some r in lib.resources("google_bigquery_dataset")
	some a in object.get(r.values, "access", [])
	public_member(object.get(a, "special_group", ""))
	f := lib.finding("TFY-GCP-003", r, "high", "baseline", "BigQuery dataset is accessible to allUsers or allAuthenticatedUsers", "Remove the public access entry.")
}

port_covers(spec, port) if to_number(spec) == port

port_covers(spec, port) if {
	contains(spec, "-")
	parts := split(spec, "-")
	to_number(parts[0]) <= port
	port <= to_number(parts[1])
}

admin_allow(a) if {
	lower(object.get(a, "protocol", "")) in {"tcp", "all"}
	count(object.get(a, "ports", [])) == 0
}

admin_allow(a) if {
	lower(object.get(a, "protocol", "")) in {"tcp", "all"}
	some spec in object.get(a, "ports", [])
	some p in lib.admin_ports
	port_covers(spec, p)
}

findings contains f if {
	some r in lib.resources("google_compute_firewall")
	upper(lib.val(r, "direction", "INGRESS")) == "INGRESS"
	some src in lib.val(r, "source_ranges", [])
	lib.public_cidr(src)
	some a in object.get(r.values, "allow", [])
	admin_allow(a)
	f := lib.finding("TFY-GCP-004", r, "high", "baseline", "Firewall allows SSH or RDP from the internet", "Restrict source_ranges, or use IAP TCP forwarding (35.235.240.0/20) for administrative access.")
}

findings contains f if {
	some r in lib.resources("google_sql_database_instance")
	s := lib.first(r.values, "settings")
	ip := lib.first(s, "ip_configuration")
	some n in object.get(ip, "authorized_networks", [])
	lib.public_cidr(object.get(n, "value", ""))
	f := lib.finding("TFY-GCP-005", r, "high", "baseline", "Cloud SQL accepts connections from any address", "Remove 0.0.0.0/0 from authorized_networks; use private IP or the Cloud SQL Auth Proxy.")
}

findings contains f if {
	some r in lib.resources("google_sql_database_instance")
	not lib.unknown(r, "settings")
	s := lib.first(r.values, "settings")
	ip := lib.first(s, "ip_configuration")
	not object.get(ip, "ssl_mode", "") in {"ENCRYPTED_ONLY", "TRUSTED_CLIENT_CERTIFICATE_REQUIRED"}
	object.get(ip, "require_ssl", false) != true
	f := lib.finding("TFY-GCP-006", r, "medium", "cis", "Cloud SQL does not require SSL", "Set settings.ip_configuration.ssl_mode = \"ENCRYPTED_ONLY\" (or TRUSTED_CLIENT_CERTIFICATE_REQUIRED).")
}

findings contains f if {
	some r in lib.resources("google_compute_instance")
	sa := lib.first(r.values, "service_account")
	some scope in object.get(sa, "scopes", [])
	scope in {"cloud-platform", "https://www.googleapis.com/auth/cloud-platform"}
	default_sa(object.get(sa, "email", ""))
	f := lib.finding("TFY-GCP-007", r, "medium", "cis", "Instance uses the default service account with full API access", "Use a dedicated service account with only the roles the workload needs.")
}

findings contains f if {
	some r in lib.resources("google_compute_instance")
	md := lib.val(r, "metadata", {})
	lower(object.get(md, "enable-oslogin", "")) == "false"
	f := lib.finding("TFY-GCP-008", r, "medium", "cis", "OS Login is disabled on the instance", "Remove enable-oslogin = FALSE or set it to TRUE.")
}

findings contains f if {
	some r in lib.resources("google_compute_instance")
	not lib.unknown(r, "shielded_instance_config")
	sh := lib.first(r.values, "shielded_instance_config")
	object.get(sh, "enable_secure_boot", false) != true
	f := lib.finding("TFY-GCP-009", r, "low", "cis", "Shielded VM secure boot is off", "Add shielded_instance_config { enable_secure_boot = true } (needs a Shielded VM compatible image).")
}

rotation_seconds(p) := to_number(trim_suffix(p, "s"))

title_rotation := "KMS key is not rotated at least every 90 days"

fix_rotation := "Set rotation_period = \"7776000s\" or less."

findings contains f if {
	some r in lib.resources("google_kms_crypto_key")
	not lib.unknown(r, "rotation_period")
	lib.val(r, "rotation_period", "") == ""
	f := lib.finding("TFY-GCP-010", r, "medium", "cis", title_rotation, fix_rotation)
}

findings contains f if {
	some r in lib.resources("google_kms_crypto_key")
	p := lib.val(r, "rotation_period", "")
	p != ""
	rotation_seconds(p) > 7776000
	f := lib.finding("TFY-GCP-010", r, "medium", "cis", title_rotation, fix_rotation)
}

findings contains f if {
	some r in lib.resources("google_compute_subnetwork")
	not lib.unknown(r, "log_config")
	count(object.get(r.values, "log_config", [])) == 0
	f := lib.finding("TFY-GCP-011", r, "low", "cis", "Subnet has no VPC flow logs", "Add a log_config block to the subnetwork.")
}
