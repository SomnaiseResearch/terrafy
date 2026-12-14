package terrafy.rules.azure

import data.terrafy.lib
import rego.v1

findings contains f if {
	some r in lib.resources("azurerm_storage_account")
	some k in ["https_traffic_only_enabled", "enable_https_traffic_only"]
	lib.known_false(r, k)
	f := lib.finding("TFY-AZ-001", r, "high", "baseline", "Storage account accepts unencrypted HTTP", sprintf("Set %s = true.", [k]))
}

findings contains f if {
	some r in lib.resources("azurerm_storage_account")
	lib.val(r, "min_tls_version", "TLS1_2") in {"TLS1_0", "TLS1_1"}
	f := lib.finding("TFY-AZ-002", r, "high", "baseline", "Storage account allows TLS versions below 1.2", "Set min_tls_version = \"TLS1_2\".")
}

findings contains f if {
	some r in lib.resources("azurerm_storage_account")
	lib.val(r, "allow_nested_items_to_be_public", false) == true
	f := lib.finding("TFY-AZ-003", r, "high", "baseline", "Storage account allows public blob access", "Set allow_nested_items_to_be_public = false.")
}

# network_closed holds when public network access is off (azurerm 4 and 5
# spell it differently) or the storage firewall denies by default.
network_closed(r) if lib.known_false(r, "public_network_access_enabled")

network_closed(r) if lib.val(r, "public_network_access", "") == "Disabled"

network_closed(r) if {
	rules := lib.first(r.values, "network_rules")
	object.get(rules, "default_action", "") == "Deny"
}

network_closed(r) if {
	some n in lib.resources("azurerm_storage_account_network_rules")
	r.address in object.get(n.refs, "storage_account_id", [])
	lib.val(n, "default_action", "") == "Deny"
}

network_closed(r) if lib.unknown(r, "public_network_access_enabled")

network_closed(r) if lib.unknown(r, "network_rules")

findings contains f if {
	some r in lib.resources("azurerm_storage_account")
	not network_closed(r)
	f := lib.finding("TFY-AZ-004", r, "low", "cis", "Storage account network access is not denied by default", "Add network_rules { default_action = \"Deny\" } with the networks that need access, or turn public network access off (public_network_access_enabled = false in azurerm 4, public_network_access = \"Disabled\" in azurerm 5) and use private endpoints.")
}

findings contains f if {
	some r in lib.resources("azurerm_key_vault")
	not lib.unknown(r, "purge_protection_enabled")
	lib.val(r, "purge_protection_enabled", false) == false
	f := lib.finding("TFY-AZ-005", r, "medium", "cis", "Key Vault purge protection is disabled", "Set purge_protection_enabled = true (it cannot be turned off again).")
}

port_covers(range, port) if range == "*"

port_covers(range, port) if to_number(range) == port

port_covers(range, port) if {
	contains(range, "-")
	parts := split(range, "-")
	to_number(parts[0]) <= port
	port <= to_number(parts[1])
}

admin_rule(rule) if {
	lower(object.get(rule, "direction", "")) == "inbound"
	lower(object.get(rule, "access", "")) == "allow"
	lower(object.get(rule, "protocol", "*")) in {"tcp", "*"}
	sources := array.concat([object.get(rule, "source_address_prefix", "")], object.get(rule, "source_address_prefixes", []))
	some s in sources
	lib.public_source(s)
	ranges := array.concat([object.get(rule, "destination_port_range", "")], object.get(rule, "destination_port_ranges", []))
	some rg in ranges
	some p in lib.admin_ports
	port_covers(rg, p)
}

findings contains f if {
	some r in lib.resources("azurerm_network_security_rule")
	admin_rule(r.values)
	f := lib.finding("TFY-AZ-006", r, "high", "baseline", "Network security rule allows SSH or RDP from the internet", "Restrict the source to known address ranges or use Azure Bastion.")
}

findings contains f if {
	some r in lib.resources("azurerm_network_security_group")
	some rule in object.get(r.values, "security_rule", [])
	admin_rule(rule)
	f := lib.finding("TFY-AZ-006", r, "high", "baseline", "Network security group allows SSH or RDP from the internet", "Restrict the source to known address ranges or use Azure Bastion.")
}

findings contains f if {
	some r in lib.resources("azurerm_mssql_server")
	not lib.unknown(r, "public_network_access_enabled")
	lib.val(r, "public_network_access_enabled", true) == true
	f := lib.finding("TFY-AZ-007", r, "medium", "cis", "SQL server is reachable from public networks", "Set public_network_access_enabled = false and use private endpoints.")
}

findings contains f if {
	some r in lib.resources("azurerm_mssql_firewall_rule")
	lib.val(r, "start_ip_address", "") == "0.0.0.0"
	lib.val(r, "end_ip_address", "") == "255.255.255.255"
	f := lib.finding("TFY-AZ-012", r, "high", "baseline", "SQL firewall rule admits every internet address", "Allow only the address ranges that need access, or use private endpoints.")
}

findings contains f if {
	some r in lib.resources("azurerm_mssql_server")
	lib.val(r, "minimum_tls_version", "1.2") in {"1.0", "1.1", "Disabled"}
	f := lib.finding("TFY-AZ-008", r, "high", "baseline", "SQL server allows TLS versions below 1.2", "Set minimum_tls_version = \"1.2\".")
}

findings contains f if {
	some t in ["azurerm_linux_web_app", "azurerm_windows_web_app", "azurerm_linux_function_app", "azurerm_windows_function_app"]
	some r in lib.resources(t)
	not lib.unknown(r, "https_only")
	lib.val(r, "https_only", false) == false
	f := lib.finding("TFY-AZ-009", r, "high", "baseline", "App Service accepts HTTP", "Set https_only = true.")
}

findings contains f if {
	some t in ["azurerm_linux_web_app", "azurerm_windows_web_app"]
	some r in lib.resources(t)
	sc := lib.first(r.values, "site_config")
	object.get(sc, "minimum_tls_version", "1.2") in {"1.0", "1.1"}
	f := lib.finding("TFY-AZ-010", r, "medium", "cis", "App Service allows TLS versions below 1.2", "Set site_config.minimum_tls_version = \"1.2\".")
}

findings contains f if {
	some r in lib.resources("azurerm_postgresql_flexible_server_configuration")
	lib.val(r, "name", "") == "require_secure_transport"
	lower(lib.val(r, "value", "on")) == "off"
	f := lib.finding("TFY-AZ-011", r, "high", "baseline", "PostgreSQL server allows connections without TLS", "Keep require_secure_transport on.")
}
