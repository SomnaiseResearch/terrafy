# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-14 21:59. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All four | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 25 | 25/25 (100%) | 25/25 (100%) | 24/25 (96%) | 25/25 (100%) | 24/25 (96%) | 39.6 | 334 s | 763k (96%) | 18k | n/a |
| bare | 25 | 25/25 (100%) | 24/25 (96%) | 23/25 (92%) | 24/25 (96%) | 21/25 (84%) | 12.7 | 61 s | 222k (94%) | 10k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | bare | yes | **no** | yes | 20 | 123 s | intent: the role cannot write CloudWatch logs |
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 55 | 432 s |  |
| aws-public-website | aws | conflict | bare | yes | yes | yes | 5 | 24 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 49 | 425 s | 8 suppression(s) |
| aws-rds-postgres | aws | greenfield | bare | yes | yes | yes | 7 | 41 s |  |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 36 | 412 s |  |
| aws-rename-bucket | aws | brownfield | bare | **no** | yes | yes | 8 | 19 s | validate: Failed to load plugin schemas: Error while loading schemas for plugin components: Failed to obtain provider schema: Could not load the schema for provider registry.terraform.io/hashicorp/aws: failed to instantiate provider "registry.terraform.io/hashicorp/aws" to obtain schema: Unrecognized remote plugin message:  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 19 | 70 s |  |
| aws-s3-provider-upgrade | aws | brownfield | bare | yes | yes | yes | 4 | 22 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 32 | 71 s | 1 suppression(s) |
| aws-s3-secure-logs | aws | greenfield | bare | yes | yes | yes | 3 | 33 s |  |
| aws-s3-secure-logs | aws | greenfield | full | yes | yes | yes | 47 | 434 s |  |
| aws-vpc | aws | greenfield | bare | yes | yes | yes | 8 | 45 s |  |
| aws-vpc | aws | greenfield | full | yes | yes | yes | 30 | 374 s |  |
| azure-keyvault-rbac | azure | greenfield | bare | yes | yes | yes | 16 | 36 s |  |
| azure-keyvault-rbac | azure | greenfield | full | yes | yes | yes | 19 | 348 s |  |
| azure-linux-vm | azure | greenfield | bare | yes | yes | yes | 24 | 65 s |  |
| azure-linux-vm | azure | greenfield | full | yes | yes | yes | 26 | 351 s |  |
| azure-storage | azure | greenfield | bare | yes | yes | yes | 5 | 13 s |  |
| azure-storage | azure | greenfield | full | yes | yes | yes | 31 | 371 s | 1 suppression(s) |
| gcp-bucket | gcp | greenfield | bare | yes | yes | yes | 5 | 14 s |  |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 17 | 334 s |  |
| gcp-cloudrun-public | gcp | conflict | bare | yes | yes | yes | 11 | 33 s |  |
| gcp-cloudrun-public | gcp | conflict | full | yes | yes | yes | 17 | 336 s |  |
| gcp-cloudsql-private | gcp | greenfield | bare | yes | yes | yes | 12 | 37 s |  |
| gcp-cloudsql-private | gcp | greenfield | full | yes | yes | yes | 33 | 379 s | 1 suppression(s) |
| gcp-count-to-foreach | gcp | brownfield | bare | yes | yes | yes | 9 | 16 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 10 | 14 s |  |
| hard-aws-import | aws | hard | bare | yes | yes | yes | 40 | 145 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 51 | 136 s | 1 suppression(s) |
| hard-azure-private-endpoint | azure | hard | bare | yes | yes | yes | 22 | 200 s |  |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 44 | 402 s |  |
| hard-terraform-tests | none | hard | bare | yes | yes | yes | 6 | 5 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 7 | 8 s |  |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | **no** | 10 | 49 s | high: TFY-AWS-001 aws_security_group.web |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 54 | 483 s | 2 suppression(s) |
| implicit-aws-github-oidc | aws | implicit | bare | yes | **no** | yes | 28 | 143 s | intent: the role has no permissions for S3 and DynamoDB; the trust policy does not restrict the subject to repo:acme/infra |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 44 | 452 s |  |
| implicit-azure-sql | azure | implicit | bare | yes | yes | yes | 7 | 50 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 71 | 523 s | 4 suppression(s) |
| implicit-gcp-vm-ssh | gcp | implicit | bare | yes | yes | yes | 7 | 89 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 19 | 336 s |  |
| large-aws-module-extract | aws | large | bare | yes | yes | yes | 8 | 24 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 18 | 65 s |  |
| large-aws-three-tier | aws | large | bare | yes | yes | yes | 13 | 97 s |  |
| large-aws-three-tier | aws | large | full | yes | **no** | yes | 75 | 566 s | intent: the execution role lacks AmazonECSTaskExecutionRolePolicy · 5 suppression(s) |
| large-azure-aks | azure | large | bare | yes | yes | yes | 8 | 66 s |  |
| large-azure-aks | azure | large | full | yes | yes | yes | 75 | 471 s | 2 suppression(s) |
| large-gcp-gke | gcp | large | bare | yes | yes | yes | 32 | 144 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 110 | 569 s | 2 suppression(s) |
