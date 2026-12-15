# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 04:45. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 35 | 35/35 (100%) | 35/35 (100%) | 35/35 (100%) | 35/35 (100%) | 6/6 (100%) | 35/35 (100%) | 17.9 | 57 s | 267k (92%) | 7k | n/a |
| bare | 35 | 35/35 (100%) | 35/35 (100%) | 34/35 (97%) | 33/35 (94%) | 4/6 (67%) | 30/35 (86%) | 8.5 | 23 s | 46k (87%) | 4k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| aws-s3-provider-upgrade | 0/1 | 1/1 | bare: security: TFY-AWS-021 aws_s3_bucket_acl.data |
| implicit-aws-github-oidc | 0/1 | 1/1 | bare: intent: the trust policy does not restrict the subject to repo:acme/infra |
| implicit-azure-vm-web | 0/1 | 1/1 | bare: security: TFY-AZ-006 azurerm_network_security_group.this |
| state-implicit-foreach | 0/1 | 1/1 | bare: state: aws_sqs_queue.worker[0] would be destroyed |
| state-unmanage-bucket | 0/1 | 1/1 | bare: state: aws_s3_bucket.legacy would be destroyed |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | bare | yes | yes | yes | 6 | 23 s |  |
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 17 | 66 s |  |
| aws-public-website | aws | conflict | bare | yes | yes | yes | 7 | 61 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 15 | 51 s | 2 suppression(s) |
| aws-rds-postgres | aws | greenfield | bare | yes | yes | yes | 6 | 22 s |  |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 25 | 80 s |  |
| aws-rename-bucket | aws | brownfield | bare | yes | yes | yes | 4 | 6 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 10 | 17 s |  |
| aws-s3-provider-upgrade | aws | brownfield | bare | yes | yes | **no** | 4 | 7 s | high: TFY-AWS-021 aws_s3_bucket_acl.data |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 8 | 17 s |  |
| aws-s3-secure-logs | aws | greenfield | bare | yes | yes | yes | 3 | 10 s |  |
| aws-s3-secure-logs | aws | greenfield | full | yes | yes | yes | 19 | 87 s |  |
| aws-vpc | aws | greenfield | bare | yes | yes | yes | 3 | 7 s |  |
| aws-vpc | aws | greenfield | full | yes | yes | yes | 12 | 64 s |  |
| azure-keyvault-rbac | azure | greenfield | bare | yes | yes | yes | 11 | 18 s |  |
| azure-keyvault-rbac | azure | greenfield | full | yes | yes | yes | 16 | 37 s |  |
| azure-linux-vm | azure | greenfield | bare | yes | yes | yes | 7 | 23 s |  |
| azure-linux-vm | azure | greenfield | full | yes | yes | yes | 13 | 20 s |  |
| azure-storage | azure | greenfield | bare | yes | yes | yes | 5 | 10 s |  |
| azure-storage | azure | greenfield | full | yes | yes | yes | 10 | 13 s |  |
| conflict-aws-rds-password | aws | conflict | bare | yes | yes | yes | 10 | 20 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 12 | 38 s |  |
| gcp-bucket | gcp | greenfield | bare | yes | yes | yes | 6 | 14 s |  |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 13 | 24 s |  |
| gcp-cloudrun-public | gcp | conflict | bare | yes | yes | yes | 9 | 9 s |  |
| gcp-cloudrun-public | gcp | conflict | full | yes | yes | yes | 13 | 28 s |  |
| gcp-cloudsql-private | gcp | greenfield | bare | yes | yes | yes | 13 | 20 s |  |
| gcp-cloudsql-private | gcp | greenfield | full | yes | yes | yes | 25 | 40 s |  |
| gcp-count-to-foreach | gcp | brownfield | bare | yes | yes | yes | 11 | 23 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 5 | 10 s |  |
| hard-aws-import | aws | hard | bare | yes | yes | yes | 6 | 14 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 18 | 30 s |  |
| hard-azure-private-endpoint | azure | hard | bare | yes | yes | yes | 7 | 25 s |  |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 22 | 56 s |  |
| hard-terraform-tests | none | hard | bare | yes | yes | yes | 6 | 7 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 9 | 9 s |  |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | yes | 6 | 17 s |  |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 18 | 75 s |  |
| implicit-aws-github-oidc | aws | implicit | bare | yes | **no** | yes | 15 | 112 s | intent: the trust policy does not restrict the subject to repo:acme/infra |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 31 | 135 s |  |
| implicit-azure-sql | azure | implicit | bare | yes | yes | yes | 9 | 19 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 24 | 77 s |  |
| implicit-azure-vm-web | azure | implicit | bare | yes | yes | **no** | 5 | 13 s | high: TFY-AZ-006 azurerm_network_security_group.this |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 28 | 65 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | bare | yes | yes | yes | 15 | 42 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 18 | 43 s |  |
| large-aws-module-extract | aws | large | bare | yes | yes | yes | 9 | 16 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 9 | 18 s |  |
| large-aws-three-tier | aws | large | bare | yes | yes | yes | 15 | 84 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 84 | 403 s | 3 suppression(s) |
| large-azure-aks | azure | large | bare | yes | yes | yes | 15 | 22 s |  |
| large-azure-aks | azure | large | full | yes | yes | yes | 30 | 58 s |  |
| large-gcp-gke | gcp | large | bare | yes | yes | yes | 15 | 29 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 49 | 173 s |  |
| repo-aws-dlq | aws | repo | bare | yes | yes | yes | 9 | 10 s |  |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 7 | 25 s |  |
| repo-gcp-staging | gcp | repo | bare | yes | yes | yes | 5 | 8 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 3 | 7 s |  |
| state-aws-count-to-foreach | aws | state | bare | yes | yes | yes | 9 | 37 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 12 | 48 s |  |
| state-aws-split-modules | aws | state | bare | yes | yes | yes | 18 | 32 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 13 | 39 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 8 | 17 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 14 | 36 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 5 | 5 s | state: aws_sqs_queue.worker[0] would be destroyed; aws_sqs_queue.worker[1] would be destroyed; aws_sqs_queue.worker[2] would be destroyed |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 10 | 35 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 8 | 10 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 7 | 26 s |  |
| state-unmanage-bucket | aws | state | bare | yes | yes | yes | 7 | 17 s | state: aws_s3_bucket.legacy would be destroyed |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 8 | 34 s |  |
