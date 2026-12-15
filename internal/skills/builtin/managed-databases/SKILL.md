---
name: managed-databases
description: "Build managed databases with Terraform (Amazon RDS and Aurora, Cloud SQL, Azure SQL and PostgreSQL Flexible Server): private networking, encryption, managed passwords, backups, deletion protection and parameter settings that enforce TLS."
---
# Managed databases

Confirm argument names with `tf_schema` for the provider version in use; several of these arguments were added or renamed in recent major versions.

## Secrets
- Never write a password into the code or a tfvars file.
- Prefer passwords the cloud generates and stores:
  - RDS and Aurora: `manage_master_user_password = true` keeps the master password in Secrets Manager, and `master_user_secret_kms_key_id` picks the KMS key. It replaces `password`; do not set both.
  - Azure and Cloud SQL: an Entra ID or IAM administrator instead of a local one where the engine supports it.
- Otherwise use a write-only argument (names end in `_wo`, Terraform 1.11 and later) fed by an ephemeral value (`ephemeral "random_password"` or `ephemeral "aws_secretsmanager_secret_version"`, Terraform 1.10 and later), so the password never reaches the state.

## Network
- No public endpoint:
  - RDS: `publicly_accessible = false` and an `aws_db_subnet_group` with private subnets.
  - Cloud SQL: `ip_configuration { ipv4_enabled = false, private_network = ... }`. Private IP needs a `google_compute_global_address` with purpose `VPC_PEERING` and a `google_service_networking_connection`; make the instance depend on the connection.
  - Azure SQL: `public_network_access_enabled = false` and a private endpoint with its private DNS zone.
  - PostgreSQL Flexible Server: `delegated_subnet_id` with `private_dns_zone_id`, or a private endpoint.
- Allow the port only from the application's security group or subnet, never from 0.0.0.0/0.

## Encryption and TLS
- Storage encryption at rest:
  - RDS: `storage_encrypted = true`, with `kms_key_id` when the user wants a customer managed key. It cannot be switched on later without a replacement, so set it from the start.
  - Cloud SQL and Azure encrypt by default.
- Require TLS:
  - PostgreSQL on RDS: a parameter group with `rds.force_ssl = 1`.
  - MySQL on RDS: `require_secure_transport = 1`.
  - Cloud SQL: `ssl_mode = "ENCRYPTED_ONLY"` or stricter, in `ip_configuration`.
  - Azure SQL: `minimum_tls_version = "1.2"`.

## Durability
- Backups: retention of at least 7 days (RDS `backup_retention_period`), point-in-time recovery on Cloud SQL (`backup_configuration { enabled = true, point_in_time_recovery_enabled = true }`), and `copy_tags_to_snapshot = true` on RDS.
- Protection against accidental deletion:
  - RDS: `deletion_protection = true`, plus `skip_final_snapshot = false` with a `final_snapshot_identifier`.
  - Cloud SQL: Terraform's `deletion_protection` (on by default) and the API-side `settings.deletion_protection_enabled`.
  - A plan that replaces a database destroys its data: read tf_plan's replacement reasons before any change to engine, storage encryption, subnet group or identifier.
- Production: Multi-AZ on RDS (`multi_az = true`), regional availability on Cloud SQL (`availability_type = "REGIONAL"`), zone redundancy on Azure where the tier offers it. Ask before adding them to a development setup; they double the cost.

## Changes and upgrades
- `apply_immediately = false` for production RDS instances, so changes wait for the maintenance window; say so when a change needs a restart.
- Major engine upgrades need `allow_major_version_upgrade = true` on RDS and a compatible parameter group family; plan them as a migration.
