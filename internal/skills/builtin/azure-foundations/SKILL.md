---
name: azure-foundations
description: "Structure azurerm Terraform for Azure: provider setup (azurerm 4 and later), naming and tagging, resource groups, identities, networking and secure storage, key vault and AzAPI for gaps."
---
# Azure foundations

## Provider
```hcl
provider "azurerm" {
  features {}
  subscription_id = var.subscription_id
}
```
- `features {}` is required. azurerm 4 also requires `subscription_id` (or ARM_SUBSCRIPTION_ID).
- Check the current major version with `tf_registry` (provider_versions = hashicorp/azurerm) before you pin new code; azurerm 5 has been released. When the project or your habits are on an older major version, read that version's upgrade guide with `tf_docs` (kind guide) instead of assuming 4.x arguments still exist.
- Authenticate with Azure CLI locally and with OIDC (workload identity federation) in CI; never client secrets in code.
- Use the AzAPI provider for resources or properties azurerm does not support yet.

## Conventions
- Names follow a convention (for example the Cloud Adoption Framework abbreviations: `rg-`, `vnet-`, `st` ...); storage account names are 3 to 24 lowercase letters and digits, globally unique.
- Tag every resource (environment, owner, cost center); resource groups group resources with the same lifecycle.
- Use managed identities (system or user assigned) instead of keys; grant roles with `azurerm_role_assignment` at the narrowest scope.

## Secure defaults
- Storage accounts: minimum TLS 1.2, HTTPS only, no public blob access, public network access disabled or restricted with network rules and private endpoints, shared key access disabled where clients support Entra ID. Argument names changed in azurerm 4 (for example the HTTPS-only flag); confirm them with `tf_schema`.
- Key Vault: RBAC authorization, purge protection and soft delete, network restrictions.
- Databases and caches: private endpoints, no public network access, TLS enforced.
- Diagnostic settings to a Log Analytics workspace for audit logs.

## Networking
- Hub and spoke VNets with peering; NSGs per subnet; private DNS zones for private endpoints.
- Subnet delegation for services that need it; plan address spaces up front.
