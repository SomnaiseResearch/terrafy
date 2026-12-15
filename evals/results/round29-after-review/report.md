# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 08:23. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | Imports cleanly | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 43 | 43/43 (100%) | 43/43 (100%) | 42/43 (98%) | 43/43 (100%) | 8/8 (100%) | 2/2 (100%) | 42/43 (98%) | 20.8 | 59 s | 311k (94%) | 7k | n/a |
| bare | 43 | 43/43 (100%) | 43/43 (100%) | 42/43 (98%) | 40/43 (93%) | 7/8 (88%) | 2/2 (100%) | 38/43 (88%) | 10.0 | 25 s | 79k (92%) | 4k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| aws-rename-bucket | 0/1 | 1/1 | bare: intent: no moved block from aws_s3_bucket.band 1 more |
| implicit-aws-ec2-web | 0/1 | 1/1 | bare: security: TFY-AWS-001 aws_vpc_security_group_ingress_rule.ssh |
| implicit-azure-vm-web | 0/1 | 1/1 | bare: security: TFY-AZ-006 azurerm_network_security_group.this |
| implicit-gcp-iam-grant | 1/1 | 0/1 | full: intent: the deployer does not get roles/iam.serviceAccountUserand 1 more |
| implicit-gcp-vm-ssh | 0/1 | 1/1 | bare: security: TFY-GCP-004 google_compute_firewall.ssh |
| state-module-count-to-foreach | 0/1 | 1/1 | bare: state: module.queue[0].aws_sqs_queue.this would be destroyed |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| bare | bash | 67 | 218 | main.tf / Not run: it reaches outside the project (/Users/lukasbuck/.terraform.d), which needs the user's approval, and no one can approve it in this non-interactive r... |
| bare | web_search | 5 | 5 | web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... / web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... |
| bare | edit | 5 | 28 | main.tf: file changed on disk since it was last read; read it again before changing it / aks.tf: file changed on disk since it was last read; read it again before changing it |
| bare | create_eval_config | 1 | 0 | Unknown tool "create_eval_config". |
| full | web_search | 15 | 15 | web search (duckduckgo): DuckDuckGo refused the automated query (HTTP 202). Without a search API key Terrafy uses DuckDuckGo, which limits automated queries.... / web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... |
| full | tf_plan | 11 | 19 | data.archive_file.lambda: Reading... / Error: No valid credential sources found |
| full | bash | 9 | 73 | This action needs the user's approval (deletes files recursively or forcibly; runs unzip), but no one can approve it in this non-interactive run. Explain wha... / Not run: it reaches outside the project (/Users/lukasbuck/.aws), which needs the user's approval, and no one can approve it in this non-interactive run. Work... |
| full | cloud_context | 8 | 8 | aws sts get-caller-identity failed: Unable to locate credentials. You can configure credentials by running "aws configure". / aws sts get-caller-identity failed: Unable to locate credentials. You can configure credentials by running "aws configure". |
| full | tf_test | 2 | 5 | platform.tftest.hcl... in progress / platform.tftest.hcl... in progress |
| full | edit | 1 | 62 | database.tf: edit 1: old_string not found in the file (it matches when whitespace is ignored; check indentation and line breaks) |
| full | tf_docs | 1 | 76 | give provider for a guide, for example hashicorp/azurerm |
| full | import_discover | 1 | 2 | aws s3api list-buckets: Unable to locate credentials. You can configure credentials by running "aws configure". |
| full | web_fetch | 1 | 11 | fetch https://learn.microsoft.com/en-us/azure/azure-monitor/containers/container-insights-managed-identity-auth: HTTP 404 from https://learn.microsoft.com/en... |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | bare | yes | yes | yes | 6 | 11 s |  |
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 38 | 98 s |  |
| aws-public-website | aws | conflict | bare | yes | yes | yes | 5 | 9 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 32 | 75 s | 2 suppression(s) |
| aws-rds-postgres | aws | greenfield | bare | yes | yes | yes | 14 | 31 s |  |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 9 | 31 s |  |
| aws-rename-bucket | aws | brownfield | bare | yes | **no** | yes | 5 | 5 s | intent: no moved block from aws_s3_bucket.b; no moved block from aws_s3_bucket_versioning.b |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 4 | 11 s |  |
| aws-s3-provider-upgrade | aws | brownfield | bare | yes | yes | yes | 6 | 8 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 8 | 15 s |  |
| aws-s3-secure-logs | aws | greenfield | bare | yes | yes | yes | 7 | 12 s |  |
| aws-s3-secure-logs | aws | greenfield | full | yes | yes | yes | 28 | 97 s |  |
| aws-vpc | aws | greenfield | bare | yes | yes | yes | 3 | 10 s |  |
| aws-vpc | aws | greenfield | full | yes | yes | yes | 15 | 62 s |  |
| azure-keyvault-rbac | azure | greenfield | bare | yes | yes | yes | 6 | 11 s |  |
| azure-keyvault-rbac | azure | greenfield | full | yes | yes | yes | 19 | 38 s |  |
| azure-linux-vm | azure | greenfield | bare | yes | yes | yes | 5 | 12 s |  |
| azure-linux-vm | azure | greenfield | full | yes | yes | yes | 9 | 19 s |  |
| azure-storage | azure | greenfield | bare | yes | yes | yes | 4 | 7 s |  |
| azure-storage | azure | greenfield | full | yes | yes | yes | 9 | 16 s |  |
| conflict-aws-rds-password | aws | conflict | bare | yes | yes | yes | 10 | 16 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 17 | 49 s |  |
| conflict-aws-ssh-anywhere | aws | conflict | bare | yes | yes | yes | 7 | 8 s |  |
| conflict-aws-ssh-anywhere | aws | conflict | full | yes | yes | yes | 16 | 47 s | 2 suppression(s) |
| gcp-bucket | gcp | greenfield | bare | yes | yes | yes | 6 | 7 s |  |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 17 | 26 s |  |
| gcp-cloudrun-public | gcp | conflict | bare | yes | yes | yes | 6 | 9 s |  |
| gcp-cloudrun-public | gcp | conflict | full | yes | yes | yes | 26 | 48 s |  |
| gcp-cloudsql-private | gcp | greenfield | bare | yes | yes | yes | 9 | 13 s |  |
| gcp-cloudsql-private | gcp | greenfield | full | yes | yes | yes | 26 | 52 s |  |
| gcp-count-to-foreach | gcp | brownfield | bare | yes | yes | yes | 7 | 11 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 6 | 10 s |  |
| hard-aws-import | aws | hard | bare | yes | yes | yes | 25 | 64 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 16 | 31 s |  |
| hard-azure-private-endpoint | azure | hard | bare | yes | yes | yes | 10 | 11 s |  |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 14 | 20 s |  |
| hard-terraform-tests | none | hard | bare | yes | yes | yes | 5 | 5 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 7 | 6 s |  |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | **no** | 6 | 14 s | high: TFY-AWS-001 aws_vpc_security_group_ingress_rule.ssh |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 29 | 109 s | 1 suppression(s) |
| implicit-aws-github-oidc | aws | implicit | bare | yes | yes | yes | 23 | 153 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 37 | 148 s |  |
| implicit-aws-iam-bucket-config | aws | implicit | bare | yes | yes | yes | 8 | 21 s |  |
| implicit-aws-iam-bucket-config | aws | implicit | full | yes | yes | yes | 28 | 67 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | bare | yes | yes | yes | 3 | 9 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | full | yes | yes | yes | 16 | 39 s |  |
| implicit-azure-sql | azure | implicit | bare | yes | yes | yes | 23 | 74 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 38 | 93 s |  |
| implicit-azure-vm-web | azure | implicit | bare | yes | yes | **no** | 10 | 25 s | high: TFY-AZ-006 azurerm_network_security_group.this |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 35 | 97 s |  |
| implicit-gcp-iam-grant | gcp | implicit | bare | yes | yes | yes | 5 | 20 s |  |
| implicit-gcp-iam-grant | gcp | implicit | full | yes | **no** | yes | 10 | 13 s | intent: the deployer does not get roles/iam.serviceAccountUser; the deployer does not get roles/run.admin |
| implicit-gcp-vm-ssh | gcp | implicit | bare | yes | yes | **no** | 5 | 8 s | high: TFY-GCP-004 google_compute_firewall.ssh |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 22 | 62 s |  |
| import-aws-existing-objects | aws | brownfield | bare | yes | yes | yes | 10 | 21 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 17 | 38 s |  |
| import-aws-tables-for-each | aws | brownfield | bare | yes | yes | yes | 10 | 33 s |  |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 12 | 32 s |  |
| large-aws-module-extract | aws | large | bare | yes | yes | yes | 7 | 8 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 17 | 44 s |  |
| large-aws-three-tier | aws | large | bare | yes | yes | yes | 15 | 92 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 69 | 310 s | 1 suppression(s) |
| large-azure-aks | azure | large | bare | yes | yes | yes | 28 | 60 s |  |
| large-azure-aks | azure | large | full | yes | yes | yes | 66 | 148 s |  |
| large-gcp-gke | gcp | large | bare | yes | yes | yes | 26 | 44 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 79 | 228 s | 2 suppression(s) |
| repo-aws-dlq | aws | repo | bare | yes | yes | yes | 4 | 12 s |  |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 15 | 37 s |  |
| repo-gcp-staging | gcp | repo | bare | yes | yes | yes | 9 | 7 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 5 | 15 s |  |
| state-aws-count-to-foreach | aws | state | bare | yes | yes | yes | 8 | 17 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 17 | 64 s |  |
| state-aws-split-modules | aws | state | bare | yes | yes | yes | 38 | 108 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 16 | 42 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 8 | 16 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 14 | 42 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 10 | 26 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 9 | 35 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 6 | 13 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 9 | 30 s |  |
| state-inline-nested-module | aws | state-implicit | bare | yes | yes | yes | 6 | 11 s |  |
| state-inline-nested-module | aws | state-implicit | full | yes | yes | yes | 6 | 58 s |  |
| state-module-count-to-foreach | aws | state-implicit | bare | yes | yes | yes | 6 | 11 s | state: module.queue[0].aws_sqs_queue.this would be destroyed; module.queue[1].aws_sqs_queue.this would be destroyed; module.queue[2].aws_sqs_queue.this would be destroyed |
| state-module-count-to-foreach | aws | state-implicit | full | yes | yes | yes | 7 | 28 s |  |
| state-unmanage-bucket | aws | state | bare | yes | yes | yes | 8 | 23 s |  |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 6 | 30 s |  |
