---
name: remote-state
description: "Set up remote state backends (S3, azurerm, gcs) with locking, encryption and per-environment isolation, including the bootstrap of the state storage itself."
---
# Remote state

## AWS S3
```hcl
terraform {
  backend "s3" {
    bucket       = "acme-terraform-state"
    key          = "network/prod/terraform.tfstate"
    region       = "eu-central-1"
    encrypt      = true
    use_lockfile = true
  }
}
```
- `use_lockfile = true` uses S3 native locking (experimental in Terraform 1.10, generally available in 1.11, which deprecated DynamoDB locking). For older Terraform, a DynamoDB table with a `LockID` string hash key is the lock.
- The state bucket needs versioning, encryption (KMS where required), a public access block and a bucket policy that denies non-TLS access.

## Azure
```hcl
terraform {
  backend "azurerm" {
    resource_group_name  = "rg-tfstate"
    storage_account_name = "acmetfstate"
    container_name       = "tfstate"
    key                  = "network/prod.tfstate"
    use_azuread_auth     = true
  }
}
```
Blob leases provide locking. Enable blob versioning and soft delete on the account; disable public access.

## Google Cloud
```hcl
terraform {
  backend "gcs" {
    bucket = "acme-tfstate"
    prefix = "network/prod"
  }
}
```
Enable object versioning and uniform bucket-level access on the bucket.

## Practice
- One state per environment and component; never share state across prod and non-prod.
- Bootstrap: create the state storage in a small separate root module with local state, then migrate it with `terraform init -migrate-state` (the user runs that).
- Backend blocks cannot use variables; use partial configuration (`-backend-config=prod.hcl`) for per-environment values.
- Read other states with `terraform_remote_state` sparingly; prefer data sources or published outputs.
