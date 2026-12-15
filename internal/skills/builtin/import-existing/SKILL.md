---
name: import-existing
description: "Bring existing cloud resources under Terraform management with import blocks, config generation, terraform query and the cloud-specific export tools."
---
# Importing existing resources

## Workflow
1. Discover what exists (read-only) with `import_discover`. It returns import blocks with readable names and skips addresses the module already declares; `match` narrows it by id.
   - AWS: name the resource types (S3 buckets, SQS queues, DynamoDB tables, SNS topics, Lambda functions, IAM roles, ECR repositories, log groups, KMS aliases).
   - Azure: name a resource group; its resources are mapped to azurerm types. Child objects (subnets, security rules, role assignments) are not listed: add them with `az network vnet subnet list` and similar.
   - Google Cloud: name a project; Cloud Asset Inventory results (buckets, networks, subnets, firewalls, instances, disks, addresses, routers, GKE clusters, Cloud SQL, Pub/Sub, Cloud Run, secrets, BigQuery datasets, KMS, Artifact Registry, Redis) are mapped to google types. It needs the Cloud Asset API.
   - Anything else (service accounts, IAM bindings, DNS zones, other AWS types): `aws cloudcontrol list-resources --type-name AWS::S3::Bucket` or the cloud's CLI, and write the blocks by hand with the id format from `tf_docs`.
2. Write import blocks (Terraform 1.5+):
   ```hcl
   import {
     to = aws_s3_bucket.assets
     id = "acme-assets-prod"
   }
   ```
   The `id` format is resource specific; check the Import section with `tf_docs` (section=import).
3. Generate configuration for resources without code: `terraform plan -generate-config-out=generated.tf` (still marked experimental). Review and clean the generated code: remove computed and default values, replace hardcoded IDs with references, add variables.
4. `tf_plan` until it shows only imports and no changes. Any update in the plan means the code does not match reality yet.
5. Commit the code; import blocks may be removed after the import is applied everywhere.

## Bulk discovery
- Terraform 1.14+ has `terraform query` with `list` blocks in `.tfquery.hcl` files to search for importable resources, where the provider supports list resources.
- Azure: `aztfexport` exports resource groups or queries to Terraform with import blocks.
- Google Cloud: `gcloud beta resource-config bulk-export --resource-format=terraform` (beta).
- terraformer is archived; do not recommend it.

## Safety
Imports change state when applied, never the resources themselves. Still let the user apply; with the sandbox target you cannot import real resources.
