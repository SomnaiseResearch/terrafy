---
name: gcp-foundations
description: "Structure Google Cloud Terraform: provider setup, project and API enablement, IAM without authoritative surprises, networking, storage and labels."
---
# Google Cloud foundations

## Provider
```hcl
provider "google" {
  project = var.project_id
  region  = var.region
}
```
Use `google-beta` only for features that need it. Authenticate with Application Default Credentials locally and Workload Identity Federation in CI; no service account keys in code.

## APIs
Enable services explicitly with `google_project_service` (set `disable_on_destroy = false` unless the project is owned by this config), and make resources depend on them.

## IAM: know which resources are authoritative
- `google_project_iam_policy`: replaces the whole project policy. Almost never right; it can lock everyone out.
- `google_project_iam_binding`: authoritative for one role; removes members of that role not in the list.
- `google_project_iam_member`: adds one member to one role; safe to combine.
Prefer `_member` resources, dedicated service accounts per workload and the narrowest predefined roles.

## Secure defaults
- Cloud Storage: `uniform_bucket_level_access = true`, `public_access_prevention = "enforced"`, versioning for important data, CMEK when required.
- Cloud SQL: private IP, no authorized networks of 0.0.0.0/0, SSL required, backups and deletion protection.
- Compute: no external IPs unless needed, OS Login, Shielded VM.
- Firewall: deny by default; no 0.0.0.0/0 to SSH or RDP (use IAP TCP forwarding).

## Networking
Custom-mode VPCs with explicit subnets, Private Google Access on private subnets, Cloud NAT for egress, Shared VPC for organizations.

## Labels
Lowercase keys and values; use provider `default_labels` where available.
