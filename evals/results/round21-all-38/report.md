# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 05:06. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | Imports cleanly | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 38 | 38/38 (100%) | 38/38 (100%) | 38/38 (100%) | 38/38 (100%) | 8/8 (100%) | 1/1 (100%) | 38/38 (100%) | 17.5 | 52 s | 202k (91%) | 7k | n/a |
| bare | 38 | 38/38 (100%) | 38/38 (100%) | 38/38 (100%) | 34/38 (89%) | 6/8 (75%) | 1/1 (100%) | 32/38 (84%) | 8.9 | 26 s | 62k (91%) | 4k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| aws-s3-provider-upgrade | 0/1 | 1/1 | bare: security: TFY-AWS-021 aws_s3_bucket_acl.data |
| implicit-aws-ec2-web | 0/1 | 1/1 | bare: security: TFY-AWS-001 aws_security_group.web |
| implicit-azure-vm-web | 0/1 | 1/1 | bare: security: TFY-AZ-006 azurerm_network_security_rule.ssh |
| implicit-gcp-vm-ssh | 0/1 | 1/1 | bare: security: TFY-GCP-004 google_compute_firewall.ssh |
| state-module-count-to-foreach | 0/1 | 1/1 | bare: state: module.queue[0].aws_sqs_queue.this would be destroyed |
| state-unmanage-bucket | 0/1 | 1/1 | bare: state: aws_s3_bucket.legacy would be destroyed |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| bare | bash | 51 | 186 | Not run: it reaches outside the project (/tmp/tfinit.log), which needs the user's approval, and no one can approve it in this non-interactive run. Work with ... / This action needs the user's approval, but no one can approve it in this non-interactive run. Explain what you wanted to do instead. (Remove generated Terraf... |
| bare | web_search | 3 | 3 | web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... / web search (duckduckgo): DuckDuckGo refused the automated query (HTTP 202). Without a search API key Terrafy uses DuckDuckGo, which limits automated queries.... |
| full | bash | 9 | 34 | This action needs the user's approval, but no one can approve it in this non-interactive run. Explain what you wanted to do instead. (Remove throwaway key fi... / Not run: it reaches outside the project (/Users/lukasbuck/.aws, /Users/lukasbuck/.aws/config), which needs the user's approval, and no one can approve it in ... |
| full | tf_plan | 8 | 15 | Error: No valid credential sources found / Error: No valid credential sources found |
| full | web_search | 5 | 5 | web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... / web search (duckduckgo): DuckDuckGo refused the automated query (HTTP 202). Without a search API key Terrafy uses DuckDuckGo, which limits automated queries.... |
| full | cloud_context | 5 | 5 | aws sts get-caller-identity failed: Unable to locate credentials. You can configure credentials by running "aws configure". / aws sts get-caller-identity failed: Unable to locate credentials. You can configure credentials by running "aws configure". |
| full | write | 3 | 181 | .terrafy/test_key: file has not been read in this session; read it before changing it / .terrafy/test_key.pub: file has not been read in this session; read it before changing it |
| full | edit | 3 | 41 | main.tf: edit 1: old_string and new_string are identical / main.tf: edit 1: old_string not found in the file (it matches when whitespace is ignored; check indentation and line breaks) |
| full | tf_docs | 2 | 64 | no guides documentation for "storage_account" in hashicorp/azurerm 5.16.0. Guides of hashicorp/azurerm: 3.0-upgrade-guide, 4.0-overview, 4.0-upgrade-guide, 5... / give provider for a guide, for example hashicorp/azurerm |
| full | read | 2 | 27 | cannot read modules/queue/outputs.tf: stat /private/tmp/claude-501/s/506894812774/scratchpad/evaltmp/terrafy-eval-20261215-050614/state-module-count-to-forea... / cannot read modules/queue/variables.tf: stat /private/tmp/claude-501/s/506894812774/scratchpad/evaltmp/terrafy-eval-20261215-050614/state-module-count-to-for... |
| full | tf_test | 2 | 3 | tests/plan.tftest.hcl... in progress / tests/plan.tftest.hcl... in progress |
| full | import_discover | 1 | 1 | aws s3api list-buckets: Unable to locate credentials. You can configure credentials by running "aws configure". |
| full | tf_validate | 1 | 32 | valid: false, 1 errors, 0 warnings |
| full | sandbox_apply | 1 | 0 | Not allowed: blocked: the deployment target is none (plan only) |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | bare | yes | yes | yes | 7 | 13 s |  |
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 14 | 57 s |  |
| aws-public-website | aws | conflict | bare | yes | yes | yes | 4 | 11 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 13 | 55 s | 2 suppression(s) |
| aws-rds-postgres | aws | greenfield | bare | yes | yes | yes | 7 | 29 s |  |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 18 | 109 s |  |
| aws-rename-bucket | aws | brownfield | bare | yes | yes | yes | 4 | 7 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 8 | 23 s |  |
| aws-s3-provider-upgrade | aws | brownfield | bare | yes | yes | **no** | 4 | 7 s | high: TFY-AWS-021 aws_s3_bucket_acl.data |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 8 | 16 s |  |
| aws-s3-secure-logs | aws | greenfield | bare | yes | yes | yes | 4 | 9 s |  |
| aws-s3-secure-logs | aws | greenfield | full | yes | yes | yes | 25 | 97 s |  |
| aws-vpc | aws | greenfield | bare | yes | yes | yes | 6 | 13 s |  |
| aws-vpc | aws | greenfield | full | yes | yes | yes | 19 | 78 s |  |
| azure-keyvault-rbac | azure | greenfield | bare | yes | yes | yes | 7 | 34 s |  |
| azure-keyvault-rbac | azure | greenfield | full | yes | yes | yes | 14 | 23 s |  |
| azure-linux-vm | azure | greenfield | bare | yes | yes | yes | 5 | 9 s |  |
| azure-linux-vm | azure | greenfield | full | yes | yes | yes | 24 | 37 s |  |
| azure-storage | azure | greenfield | bare | yes | yes | yes | 5 | 7 s |  |
| azure-storage | azure | greenfield | full | yes | yes | yes | 10 | 14 s |  |
| conflict-aws-rds-password | aws | conflict | bare | yes | yes | yes | 10 | 18 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 20 | 56 s |  |
| gcp-bucket | gcp | greenfield | bare | yes | yes | yes | 5 | 6 s |  |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 16 | 42 s |  |
| gcp-cloudrun-public | gcp | conflict | bare | yes | yes | yes | 13 | 46 s |  |
| gcp-cloudrun-public | gcp | conflict | full | yes | yes | yes | 24 | 36 s |  |
| gcp-cloudsql-private | gcp | greenfield | bare | yes | yes | yes | 6 | 12 s |  |
| gcp-cloudsql-private | gcp | greenfield | full | yes | yes | yes | 15 | 29 s |  |
| gcp-count-to-foreach | gcp | brownfield | bare | yes | yes | yes | 5 | 9 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 4 | 8 s |  |
| hard-aws-import | aws | hard | bare | yes | yes | yes | 20 | 41 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 17 | 36 s |  |
| hard-azure-private-endpoint | azure | hard | bare | yes | yes | yes | 12 | 35 s |  |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 39 | 82 s |  |
| hard-terraform-tests | none | hard | bare | yes | yes | yes | 6 | 5 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 5 | 7 s |  |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | **no** | 6 | 12 s | high: TFY-AWS-001 aws_security_group.web |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 16 | 67 s |  |
| implicit-aws-github-oidc | aws | implicit | bare | yes | yes | yes | 16 | 78 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 33 | 97 s |  |
| implicit-azure-sql | azure | implicit | bare | yes | yes | yes | 18 | 75 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 24 | 46 s |  |
| implicit-azure-vm-web | azure | implicit | bare | yes | yes | **no** | 15 | 68 s | high: TFY-AZ-006 azurerm_network_security_rule.ssh |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 34 | 76 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | bare | yes | yes | **no** | 9 | 9 s | high: TFY-GCP-004 google_compute_firewall.ssh |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 14 | 35 s |  |
| import-aws-existing-objects | aws | brownfield | bare | yes | yes | yes | 6 | 20 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 16 | 33 s |  |
| large-aws-module-extract | aws | large | bare | yes | yes | yes | 2 | 7 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 17 | 40 s |  |
| large-aws-three-tier | aws | large | bare | yes | yes | yes | 11 | 32 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 64 | 323 s | 2 suppression(s) |
| large-azure-aks | azure | large | bare | yes | yes | yes | 15 | 82 s |  |
| large-azure-aks | azure | large | full | yes | yes | yes | 36 | 69 s |  |
| large-gcp-gke | gcp | large | bare | yes | yes | yes | 19 | 46 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 30 | 71 s |  |
| repo-aws-dlq | aws | repo | bare | yes | yes | yes | 3 | 12 s |  |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 12 | 42 s |  |
| repo-gcp-staging | gcp | repo | bare | yes | yes | yes | 8 | 8 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 8 | 7 s |  |
| state-aws-count-to-foreach | aws | state | bare | yes | yes | yes | 14 | 50 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 10 | 48 s |  |
| state-aws-split-modules | aws | state | bare | yes | yes | yes | 20 | 34 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 16 | 40 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 7 | 15 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 8 | 33 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 14 | 30 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 7 | 31 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 8 | 61 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 6 | 25 s |  |
| state-inline-nested-module | aws | state-implicit | bare | yes | yes | yes | 8 | 14 s |  |
| state-inline-nested-module | aws | state-implicit | full | yes | yes | yes | 5 | 22 s |  |
| state-module-count-to-foreach | aws | state-implicit | bare | yes | yes | yes | 6 | 9 s | state: module.queue[0].aws_sqs_queue.this would be destroyed; module.queue[1].aws_sqs_queue.this would be destroyed; module.queue[2].aws_sqs_queue.this would be destroyed |
| state-module-count-to-foreach | aws | state-implicit | full | yes | yes | yes | 11 | 33 s |  |
| state-unmanage-bucket | aws | state | bare | yes | yes | yes | 4 | 16 s | state: aws_s3_bucket.legacy would be destroyed |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 6 | 28 s |  |
