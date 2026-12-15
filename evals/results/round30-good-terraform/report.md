# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 17:05. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | Imports cleanly | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 43 | 43/43 (100%) | 43/43 (100%) | 43/43 (100%) | 43/43 (100%) | 8/8 (100%) | 2/2 (100%) | 43/43 (100%) | 21.1 | 66 s | 395k (94%) | 10k | n/a |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| full | tf_test | 10 | 18 | tests/plan.tftest.hcl... in progress / tests/plan.tftest.hcl... in progress |
| full | bash | 5 | 47 | This action needs the user's approval (deletes files recursively or forcibly), but no one can approve it in this non-interactive run. Explain what you wanted... / This action needs the user's approval (contacts the network; runs a script; pipes downloaded content into an interpreter), but no one can approve it in this ... |
| full | tf_schema | 2 | 85 | resource "azurerm_mssql_database_user" does not exist in hashicorp/azurerm. Similar: azurerm_mssql_database, azurerm_kusto_database, azurerm_mssql_server / could not load the schema of hashicorp/google: terraform init -input=false -no-color -backend=false exited with 1: Error: Terraform encountered problems duri... |
| full | tf_plan | 1 | 12 | Error: No valid credential sources found |
| full | tf_docs | 1 | 107 | no resources documentation for "project_iam_member" in hashicorp/google 8.12.0 |
| full | tf_validate | 1 | 39 | valid: false, 1 errors, 0 warnings |
| full | web_fetch | 1 | 13 | fetch https://raw.githubusercontent.com/MicrosoftDocs/azure-monitor-docs/main/articles/azure-monitor/containers/kubernetes-monitoring-enable.md: HTTP 404 fro... |
| full | import_discover | 1 | 2 | aws s3api list-buckets: Unable to locate credentials. You can configure credentials by running "aws configure". |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 51 | 168 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 25 | 73 s | 2 suppression(s) |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 26 | 95 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 4 | 13 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 10 | 18 s |  |
| aws-s3-secure-logs | aws | greenfield | full | yes | yes | yes | 22 | 78 s |  |
| aws-vpc | aws | greenfield | full | yes | yes | yes | 12 | 46 s |  |
| azure-keyvault-rbac | azure | greenfield | full | yes | yes | yes | 20 | 52 s |  |
| azure-linux-vm | azure | greenfield | full | yes | yes | yes | 23 | 57 s |  |
| azure-storage | azure | greenfield | full | yes | yes | yes | 17 | 32 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 18 | 55 s |  |
| conflict-aws-ssh-anywhere | aws | conflict | full | yes | yes | yes | 13 | 29 s | 2 suppression(s) |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 15 | 35 s |  |
| gcp-cloudrun-public | gcp | conflict | full | yes | yes | yes | 22 | 40 s | 1 suppression(s) |
| gcp-cloudsql-private | gcp | greenfield | full | yes | yes | yes | 28 | 68 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 5 | 10 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 14 | 34 s |  |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 25 | 66 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 7 | 7 s |  |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 25 | 97 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 30 | 107 s |  |
| implicit-aws-iam-bucket-config | aws | implicit | full | yes | yes | yes | 13 | 44 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | full | yes | yes | yes | 19 | 70 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 59 | 184 s |  |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 42 | 161 s |  |
| implicit-gcp-iam-grant | gcp | implicit | full | yes | yes | yes | 11 | 15 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 28 | 86 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 15 | 34 s |  |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 13 | 26 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 15 | 36 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 47 | 260 s | 1 suppression(s) |
| large-azure-aks | azure | large | full | yes | yes | yes | 105 | 300 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 27 | 66 s |  |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 13 | 28 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 3 | 13 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 13 | 51 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 15 | 49 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 16 | 42 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 7 | 30 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 8 | 28 s |  |
| state-inline-nested-module | aws | state-implicit | full | yes | yes | yes | 14 | 83 s |  |
| state-module-count-to-foreach | aws | state-implicit | full | yes | yes | yes | 7 | 29 s |  |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 7 | 27 s |  |
