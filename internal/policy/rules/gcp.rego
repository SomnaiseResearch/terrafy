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

# grants_public holds for IAM member and binding resources that name
# allUsers or allAuthenticatedUsers.
grants_public(r) if public_member(lib.val(r, "member", ""))

grants_public(r) if {
	some m in lib.val(r, "members", [])
	public_member(m)
}

findings contains f if {
	some t in ["google_storage_bucket_iam_member", "google_storage_bucket_iam_binding"]
	some r in lib.resources(t)
	grants_public(r)
	f := lib.finding("TFY-GCP-003", r, "high", "baseline", "Bucket is granted to allUsers or allAuthenticatedUsers", "Grant roles to specific principals; a public bucket needs an explicit decision by the user.")
}

findings contains f if {
	some t in ["google_bigquery_dataset_iam_member", "google_bigquery_dataset_iam_binding"]
	some r in lib.resources(t)
	grants_public(r)
	f := lib.finding("TFY-GCP-012", r, "high", "baseline", "BigQuery dataset is granted to allUsers or allAuthenticatedUsers", "Grant dataset roles to specific principals.")
}

findings contains f if {
	some r in lib.resources("google_bigquery_dataset")
	some a in object.get(r.values, "access", [])
	some k in ["special_group", "iam_member"]
	public_member(object.get(a, k, ""))
	f := lib.finding("TFY-GCP-012", r, "high", "baseline", "BigQuery dataset is granted to allUsers or allAuthenticatedUsers", "Remove the public access entry.")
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
	object.get(ip, "ipv4_enabled", true) != false
	f := lib.finding("TFY-GCP-013", r, "low", "cis", "Cloud SQL instance has a public IP address", "Set settings.ip_configuration.ipv4_enabled = false and connect through private_network (private services access) or Private Service Connect.")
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
	some t in ["google_compute_instance", "google_compute_instance_template", "google_compute_region_instance_template"]
	some r in lib.resources(t)
	sh := lib.first(r.values, "shielded_instance_config")
	some k in ["enable_vtpm", "enable_integrity_monitoring"]
	object.get(sh, k, true) == false
	f := lib.finding("TFY-GCP-009", r, "medium", "cis", sprintf("Shielded VM protection %s is turned off", [k]), "Keep enable_vtpm and enable_integrity_monitoring at their default true (and use enable_secure_boot where the image supports it).")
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

findings contains f if {
	some r in lib.resources("google_compute_subnetwork")
	lc := lib.first(r.values, "log_config")
	count(lc) > 0
	not cis_flow_settings(lc)
	f := lib.finding("TFY-GCP-011", r, "low", "cis", "Subnet flow logs do not capture everything the benchmark asks for", "In log_config set aggregation_interval = \"INTERVAL_5_SEC\", flow_sampling = 1 and metadata = \"INCLUDE_ALL_METADATA\" (more logs cost more).")
}

cis_flow_settings(lc) if {
	object.get(lc, "aggregation_interval", "INTERVAL_5_SEC") == "INTERVAL_5_SEC"
	object.get(lc, "flow_sampling", 0.5) == 1
	object.get(lc, "metadata", "INCLUDE_ALL_METADATA") == "INCLUDE_ALL_METADATA"
}

# Project, folder and organization roles for allUsers or
# allAuthenticatedUsers reach every resource below them.
findings contains f if {
	some t in [
		"google_project_iam_member", "google_project_iam_binding",
		"google_folder_iam_member", "google_folder_iam_binding",
		"google_organization_iam_member", "google_organization_iam_binding",
	]
	some r in lib.resources(t)
	grants_public(r)
	f := lib.finding("TFY-GCP-014", r, "critical", "baseline", "Project, folder or organization role granted to allUsers or allAuthenticatedUsers", "Grant the role to specific principals; to make one service public, grant roles/run.invoker or a bucket role on that resource only.")
}

findings contains f if {
	some r in lib.resources("google_project_iam_policy")
	data_ref := object.get(r.refs, "policy_data", [])
	some addr in data_ref
	some d in lib.datas("google_iam_policy")
	d.address == addr
	some b in object.get(d.values, "binding", [])
	some m in object.get(b, "members", [])
	public_member(m)
	f := lib.finding("TFY-GCP-014", r, "critical", "baseline", "Project, folder or organization role granted to allUsers or allAuthenticatedUsers", "Grant the role to specific principals.")
}

# An IAM policy resource replaces the whole policy of the project, folder
# or organization: every grant made elsewhere (the console, other
# configurations, Google's own service agents) disappears on apply.
findings contains f if {
	some t in ["google_project_iam_policy", "google_folder_iam_policy", "google_organization_iam_policy"]
	some r in lib.resources(t)
	f := lib.finding("TFY-GCP-015", r, "high", "baseline", "IAM policy resource replaces every grant on the project, folder or organization", "Use google_project_iam_member (or the folder and organization variants) to add single grants. Keep an authoritative policy only for a project this configuration owns completely, and say so in a terrafy:ignore comment.")
}

# A binding is authoritative for its role: members of that role that are
# not listed here are removed.
findings contains f if {
	some t in ["google_project_iam_binding", "google_folder_iam_binding", "google_organization_iam_binding"]
	some r in lib.resources(t)
	f := lib.finding("TFY-GCP-016", r, "medium", "baseline", "IAM binding removes every other member of its role", "Use google_project_iam_member (or the folder and organization variants) unless this configuration should own the full member list of the role.")
}
