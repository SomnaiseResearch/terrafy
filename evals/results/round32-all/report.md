# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-16 13:07. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | Imports cleanly | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 43 | 43/43 (100%) | 43/43 (100%) | 43/43 (100%) | 43/43 (100%) | 8/8 (100%) | 2/2 (100%) | 43/43 (100%) | 22.6 | 95 s | 500k (94%) | 12k | n/a |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| full | bash | 12 | 61 | This action needs the user's approval (deletes files recursively or forcibly; terraform plan reads remote state and cloud APIs; runs unzip), but no one can a... / total 8 |
| full | tf_test | 6 | 16 | tests/private_blob.tftest.hcl... in progress / tests/private_blob.tftest.hcl... in progress |
| full | tf_docs | 2 | 116 | give provider for a guide, for example hashicorp/azurerm / give provider for a guide, for example hashicorp/azurerm |
| full | tf_diff | 2 | 15 | init failed: Unreadable module directory: Unable to evaluate directory symlink: lstat .terrafy-base/modules/app/queue: no such file or directory / init failed: Unreadable module directory: Unable to evaluate directory symlink: lstat .terrafy-base/modules/app/queue: no such file or directory |
| full | tf_validate | 1 | 53 | valid: false, 2 errors, 0 warnings |
| full | edit | 1 | 41 | main.tf: edit 2: old_string not found in the file (the first line matches line 30 when whitespace is ignored; check indentation) |
| full | tf_state | 1 | 16 | No instance found for the given address! |
| full | web_fetch | 1 | 19 | fetch https://raw.githubusercontent.com/hashicorp/terraform-provider-azurerm/v5.16.0/internal/services/containers/kubernetes_cluster_resource.go: HTTP 404 fr... |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 43 | 178 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 19 | 79 s | 2 suppression(s) |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 27 | 365 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 10 | 20 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 7 | 18 s |  |
| aws-s3-secure-logs | aws | greenfield | full | yes | yes | yes | 27 | 112 s |  |
| aws-vpc | aws | greenfield | full | yes | yes | yes | 14 | 82 s |  |
| azure-keyvault-rbac | azure | greenfield | full | yes | yes | yes | 25 | 51 s |  |
| azure-linux-vm | azure | greenfield | full | yes | yes | yes | 24 | 78 s |  |
| azure-storage | azure | greenfield | full | yes | yes | yes | 10 | 29 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 14 | 55 s |  |
| conflict-aws-ssh-anywhere | aws | conflict | full | yes | yes | yes | 11 | 189 s | 2 suppression(s) |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 14 | 185 s |  |
| gcp-cloudrun-public | gcp | conflict | full | yes | yes | yes | 24 | 61 s |  |
| gcp-cloudsql-private | gcp | greenfield | full | yes | yes | yes | 19 | 51 s | 1 suppression(s) |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 5 | 12 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 12 | 36 s |  |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 43 | 158 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 7 | 10 s |  |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 24 | 177 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 32 | 129 s |  |
| implicit-aws-iam-bucket-config | aws | implicit | full | yes | yes | yes | 15 | 52 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | full | yes | yes | yes | 21 | 133 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 65 | 276 s |  |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 38 | 148 s |  |
| implicit-gcp-iam-grant | gcp | implicit | full | yes | yes | yes | 9 | 14 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 27 | 79 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 14 | 32 s |  |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 19 | 44 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 14 | 31 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 38 | 231 s |  |
| large-azure-aks | azure | large | full | yes | yes | yes | 114 | 369 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 78 | 245 s |  |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 14 | 35 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 9 | 10 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 11 | 42 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 18 | 60 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 14 | 46 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 9 | 30 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 7 | 26 s |  |
| state-inline-nested-module | aws | state-implicit | full | yes | yes | yes | 14 | 55 s |  |
| state-module-count-to-foreach | aws | state-implicit | full | yes | yes | yes | 7 | 32 s |  |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 4 | 18 s |  |
