package policy

import "strings"

// These are Terra hardening rules, independent of the AWS research suite.
// Every rule tests a provider field. Missing or unknown values need review.
type check struct {
	cloud, id, typ, field, severity, name string
	allowed                               []any
}

var extra = []check{
	{"azure", "AZ.1", "azurerm_storage_account", "https_traffic_only_enabled", "high", "require_https", []any{true}},
	{"azure", "AZ.2", "azurerm_storage_account", "min_tls_version", "high", "require_tls_1_2_or_later", []any{"TLS1_2", "TLS1_3"}},
	{"azure", "AZ.3", "azurerm_storage_account", "allow_nested_items_to_be_public", "high", "disable_public_blob_access", []any{false}},
	{"azure", "AZ.4", "azurerm_storage_container", "container_access_type", "high", "private_container", []any{"private"}},
	{"azure", "AZ.5", "azurerm_key_vault", "purge_protection_enabled", "high", "protect_against_purge", []any{true}},
	{"azure", "AZ.6", "azurerm_mssql_server", "public_network_access_enabled", "high", "disable_public_database_access", []any{false}},
	{"gcp", "GCP.1", "google_storage_bucket", "public_access_prevention", "high", "enforce_public_access_prevention", []any{"enforced"}},
	{"gcp", "GCP.2", "google_storage_bucket", "uniform_bucket_level_access", "medium", "uniform_bucket_access", []any{true}},
	{"gcp", "GCP.3", "google_storage_bucket", "versioning.enabled", "medium", "enable_object_versioning", []any{true}},
	{"gcp", "GCP.4", "google_sql_database_instance", "settings.ip_configuration.ipv4_enabled", "high", "disable_public_ipv4", []any{false}},
	{"gcp", "GCP.5", "google_sql_database_instance", "settings.backup_configuration.enabled", "medium", "enable_database_backups", []any{true}},
	{"gcp", "GCP.6", "google_container_cluster", "private_cluster_config.enable_private_nodes", "high", "use_private_nodes", []any{true}},
}

func get(v any, path string) any {
	for _, part := range strings.Split(path, ".") {
		if values, ok := v.([]any); ok {
			if len(values) != 1 {
				return nil
			}
			v = values[0]
		}
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[part]
	}
	return v
}
func extraChecks(typ string, after map[string]any, unknown any) []Result {
	var results []Result
	for _, c := range extra {
		if c.typ != typ {
			continue
		}
		v := get(after, c.field)
		r := Result{c.cloud, c.id, c.severity, "fail", 0, []string{c.name}}
		switch {
		case v == nil || get(unknown, c.field) == true || unknown == true:
			r.Status = "review"
		default:
			for _, okValue := range c.allowed {
				if okValue == v {
					r.Status = "pass"
					r.Score = 100
					r.Criteria = []string{}
					break
				}
			}
		}
		results = append(results, r)
	}
	return results
}
