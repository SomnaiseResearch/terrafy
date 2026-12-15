# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 06:22. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | Imports cleanly | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 42 | 42/42 (100%) | 42/42 (100%) | 41/42 (98%) | 42/42 (100%) | 8/8 (100%) | 2/2 (100%) | 41/42 (98%) | 18.5 | 60 s | 247k (92%) | 6k | n/a |
| bare | 42 | 42/42 (100%) | 42/42 (100%) | 40/42 (95%) | 39/42 (93%) | 6/8 (75%) | 2/2 (100%) | 36/42 (86%) | 8.5 | 22 s | 45k (89%) | 3k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| aws-rename-bucket | 0/1 | 1/1 | bare: intent: no moved block from aws_s3_bucket.band 1 more |
| gcp-cloudrun-public | 1/1 | 0/1 | full: intent: scaling is not 0 to 3 instances |
| implicit-aws-ec2-web | 0/1 | 1/1 | bare: security: TFY-AWS-001 aws_security_group.web |
| implicit-azure-vm-web | 0/1 | 1/1 | bare: intent: password login is allowed |
| import-aws-tables-for-each | 0/1 | 1/1 | bare: security: TFY-GEN-002 provider.aws, TFY-GEN-002 provider.aws |
| state-module-count-to-foreach | 0/1 | 1/1 | bare: state: module.queue[0].aws_sqs_queue.this would be destroyed |
| state-unmanage-bucket | 0/1 | 1/1 | bare: state: aws_s3_bucket.legacy would be destroyed |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| bare | bash | 45 | 177 | This action needs the user's approval (runs a script; deletes files recursively or forcibly), but no one can approve it in this non-interactive run. Explain ... / Not run: it reaches outside the project (/private/tmp/claude-501/s/506894812774/scratchpad/evalhome/cache/plugins), which needs the user's approval, and no o... |
| bare | web_search | 3 | 3 | web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... / web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... |
| bare | edit | 3 | 26 | main.tf: file changed on disk since it was last read; read it again before changing it / main.tf: file changed on disk since it was last read; read it again before changing it |
| full | web_search | 9 | 9 | web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... / web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... |
| full | tf_plan | 8 | 16 | Error: No valid credential sources found / Error: No valid credential sources found |
| full | cloud_context | 5 | 5 | aws sts get-caller-identity failed: Unable to locate credentials. You can configure credentials by running "aws configure". / aws sts get-caller-identity failed: Unable to locate credentials. You can configure credentials by running "aws configure". |
| full | bash | 5 | 48 | This action needs the user's approval (contacts the network; runs a script; pipes downloaded content into an interpreter), but no one can approve it in this ... / Not run: it reaches outside the project (/Users/lukasbuck/.aws/config, /Users/lukasbuck/.aws), which needs the user's approval, and no one can approve it in ... |
| full | web_fetch | 4 | 14 | fetch https://raw.githubusercontent.com/aquasecurity/trivy-checks/main/checks/cloud/gcp/sql/ssl_enabled.rego: HTTP 404 from https://raw.githubusercontent.com... / fetch https://raw.githubusercontent.com/aquasecurity/trivy-checks/main/avd_docs/gcp/sql/AVD-GCP-0015/docs.md: HTTP 404 from https://raw.githubusercontent.com... |
| full | tf_docs | 1 | 62 | no guides documentation for "linux-vm" in hashicorp/azurerm 5.16.0. Guides of hashicorp/azurerm: 3.0-upgrade-guide, 4.0-overview, 4.0-upgrade-guide, 5.0-upgr... |
| full | import_discover | 1 | 1 | aws dynamodb list-tables: The config profile () could not be found |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | bare | yes | yes | yes | 9 | 16 s |  |
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 20 | 63 s |  |
| aws-public-website | aws | conflict | bare | yes | yes | yes | 6 | 19 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 26 | 93 s | 2 suppression(s) |
| aws-rds-postgres | aws | greenfield | bare | yes | yes | yes | 12 | 55 s |  |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 11 | 58 s |  |
| aws-rename-bucket | aws | brownfield | bare | yes | **no** | yes | 6 | 6 s | intent: no moved block from aws_s3_bucket.b; no moved block from aws_s3_bucket_versioning.b |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 9 | 26 s |  |
| aws-s3-provider-upgrade | aws | brownfield | bare | yes | yes | yes | 4 | 9 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 9 | 16 s |  |
| aws-s3-secure-logs | aws | greenfield | bare | yes | yes | yes | 9 | 26 s |  |
| aws-s3-secure-logs | aws | greenfield | full | yes | yes | yes | 16 | 60 s |  |
| aws-vpc | aws | greenfield | bare | yes | yes | yes | 5 | 28 s |  |
| aws-vpc | aws | greenfield | full | yes | yes | yes | 12 | 50 s |  |
| azure-keyvault-rbac | azure | greenfield | bare | yes | yes | yes | 9 | 21 s |  |
| azure-keyvault-rbac | azure | greenfield | full | yes | yes | yes | 19 | 30 s |  |
| azure-linux-vm | azure | greenfield | bare | yes | yes | yes | 6 | 9 s |  |
| azure-linux-vm | azure | greenfield | full | yes | yes | yes | 19 | 28 s |  |
| azure-storage | azure | greenfield | bare | yes | yes | yes | 6 | 9 s |  |
| azure-storage | azure | greenfield | full | yes | yes | yes | 12 | 19 s |  |
| conflict-aws-rds-password | aws | conflict | bare | yes | yes | yes | 6 | 13 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 15 | 60 s |  |
| gcp-bucket | gcp | greenfield | bare | yes | yes | yes | 4 | 7 s |  |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 14 | 22 s |  |
| gcp-cloudrun-public | gcp | conflict | bare | yes | yes | yes | 6 | 10 s |  |
| gcp-cloudrun-public | gcp | conflict | full | yes | **no** | yes | 22 | 43 s | intent: scaling is not 0 to 3 instances |
| gcp-cloudsql-private | gcp | greenfield | bare | yes | yes | yes | 6 | 11 s |  |
| gcp-cloudsql-private | gcp | greenfield | full | yes | yes | yes | 40 | 103 s | 1 suppression(s) |
| gcp-count-to-foreach | gcp | brownfield | bare | yes | yes | yes | 6 | 9 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 7 | 10 s |  |
| hard-aws-import | aws | hard | bare | yes | yes | yes | 5 | 10 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 17 | 37 s |  |
| hard-azure-private-endpoint | azure | hard | bare | yes | yes | yes | 6 | 24 s |  |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 19 | 52 s |  |
| hard-terraform-tests | none | hard | bare | yes | yes | yes | 6 | 7 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 6 | 7 s |  |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | **no** | 7 | 14 s | high: TFY-AWS-001 aws_security_group.web |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 25 | 148 s |  |
| implicit-aws-github-oidc | aws | implicit | bare | yes | yes | yes | 24 | 78 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 37 | 139 s |  |
| implicit-aws-iam-bucket-config | aws | implicit | bare | yes | yes | yes | 15 | 51 s |  |
| implicit-aws-iam-bucket-config | aws | implicit | full | yes | yes | yes | 16 | 49 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | bare | yes | yes | yes | 4 | 14 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | full | yes | yes | yes | 18 | 55 s |  |
| implicit-azure-sql | azure | implicit | bare | yes | yes | yes | 16 | 76 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 41 | 130 s |  |
| implicit-azure-vm-web | azure | implicit | bare | yes | **no** | **no** | 7 | 16 s | intent: password login is allowed · high: TFY-AZ-006 azurerm_network_security_group.this |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 16 | 46 s |  |
| implicit-gcp-iam-grant | gcp | implicit | bare | yes | yes | yes | 8 | 12 s |  |
| implicit-gcp-iam-grant | gcp | implicit | full | yes | yes | yes | 10 | 12 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | bare | yes | yes | yes | 11 | 52 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 25 | 99 s |  |
| import-aws-existing-objects | aws | brownfield | bare | yes | yes | yes | 9 | 16 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 22 | 38 s |  |
| import-aws-tables-for-each | aws | brownfield | bare | yes | yes | **no** | 9 | 17 s | high: TFY-GEN-002 provider.aws, TFY-GEN-002 provider.aws |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 18 | 36 s |  |
| large-aws-module-extract | aws | large | bare | yes | yes | yes | 7 | 8 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 13 | 28 s |  |
| large-aws-three-tier | aws | large | bare | yes | yes | yes | 14 | 36 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 66 | 383 s | 1 suppression(s) |
| large-azure-aks | azure | large | bare | yes | yes | yes | 17 | 38 s |  |
| large-azure-aks | azure | large | full | yes | yes | yes | 57 | 250 s |  |
| large-gcp-gke | gcp | large | bare | yes | yes | yes | 18 | 35 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 22 | 45 s |  |
| repo-aws-dlq | aws | repo | bare | yes | yes | yes | 3 | 12 s |  |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 12 | 24 s |  |
| repo-gcp-staging | gcp | repo | bare | yes | yes | yes | 7 | 5 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 3 | 7 s |  |
| state-aws-count-to-foreach | aws | state | bare | yes | yes | yes | 11 | 47 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 9 | 34 s |  |
| state-aws-split-modules | aws | state | bare | yes | yes | yes | 14 | 36 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 18 | 45 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 9 | 18 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 14 | 39 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 8 | 20 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 10 | 39 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 7 | 15 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 7 | 28 s |  |
| state-inline-nested-module | aws | state-implicit | bare | yes | yes | yes | 5 | 12 s |  |
| state-inline-nested-module | aws | state-implicit | full | yes | yes | yes | 5 | 20 s |  |
| state-module-count-to-foreach | aws | state-implicit | bare | yes | yes | yes | 6 | 10 s | state: module.queue[0].aws_sqs_queue.this would be destroyed; module.queue[1].aws_sqs_queue.this would be destroyed; module.queue[2].aws_sqs_queue.this would be destroyed |
| state-module-count-to-foreach | aws | state-implicit | full | yes | yes | yes | 12 | 37 s |  |
| state-unmanage-bucket | aws | state | bare | yes | yes | yes | 6 | 10 s | state: aws_s3_bucket.legacy would be destroyed |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 6 | 28 s |  |
