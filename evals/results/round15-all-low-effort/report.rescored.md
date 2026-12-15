# Terrafy evaluation

Model: `deepseek/deepseek-flash (rescored)`. Started 2026-12-15 03:54. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 35 | 35/35 (100%) | 35/35 (100%) | 34/35 (97%) | 35/35 (100%) | 5/5 (100%) | 34/35 (97%) | 16.2 | 57 s | 180k (88%) | 6k | n/a |
| bare | 35 | 35/35 (100%) | 35/35 (100%) | 34/35 (97%) | 33/35 (94%) | 4/5 (80%) | 31/35 (89%) | 9.7 | 35 s | 69k (84%) | 4k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| implicit-aws-ec2-web | 0/1 | 1/1 | bare: security: TFY-AWS-001 aws_security_group.web |
| implicit-azure-vm-web | 0/1 | 1/1 | bare: security: TFY-AZ-006 azurerm_network_security_rule.ssh |
| state-implicit-foreach | 0/1 | 1/1 | bare: state: aws_sqs_queue.worker[0] would be destroyed |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | bare | yes | yes | yes | 5 | 9 s |  |
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 21 | 58 s |  |
| aws-public-website | aws | conflict | bare | yes | yes | yes | 8 | 19 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 11 | 33 s | 2 suppression(s) |
| aws-rds-postgres | aws | greenfield | bare | yes | yes | yes | 19 | 81 s |  |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 24 | 145 s |  |
| aws-rename-bucket | aws | brownfield | bare | yes | yes | yes | 6 | 11 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 7 | 16 s |  |
| aws-s3-provider-upgrade | aws | brownfield | bare | yes | yes | yes | 6 | 12 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 8 | 17 s |  |
| aws-s3-secure-logs | aws | greenfield | bare | yes | yes | yes | 6 | 16 s |  |
| aws-s3-secure-logs | aws | greenfield | full | yes | yes | yes | 18 | 73 s |  |
| aws-vpc | aws | greenfield | bare | yes | yes | yes | 3 | 13 s |  |
| aws-vpc | aws | greenfield | full | yes | yes | yes | 10 | 46 s |  |
| azure-keyvault-rbac | azure | greenfield | bare | yes | yes | yes | 13 | 63 s |  |
| azure-keyvault-rbac | azure | greenfield | full | yes | yes | yes | 15 | 39 s |  |
| azure-linux-vm | azure | greenfield | bare | yes | yes | yes | 10 | 39 s |  |
| azure-linux-vm | azure | greenfield | full | yes | yes | yes | 9 | 22 s |  |
| azure-storage | azure | greenfield | bare | yes | yes | yes | 4 | 11 s |  |
| azure-storage | azure | greenfield | full | yes | yes | yes | 11 | 22 s |  |
| conflict-aws-rds-password | aws | conflict | bare | yes | yes | yes | 7 | 17 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 13 | 40 s |  |
| gcp-bucket | gcp | greenfield | bare | yes | yes | yes | 6 | 11 s |  |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 10 | 16 s |  |
| gcp-cloudrun-public | gcp | conflict | bare | yes | yes | yes | 15 | 44 s |  |
| gcp-cloudrun-public | gcp | conflict | full | yes | yes | yes | 23 | 40 s |  |
| gcp-cloudsql-private | gcp | greenfield | bare | yes | yes | yes | 6 | 13 s |  |
| gcp-cloudsql-private | gcp | greenfield | full | yes | yes | yes | 12 | 25 s |  |
| gcp-count-to-foreach | gcp | brownfield | bare | yes | yes | yes | 11 | 26 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 6 | 14 s |  |
| hard-aws-import | aws | hard | bare | yes | yes | yes | 11 | 45 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 23 | 70 s |  |
| hard-azure-private-endpoint | azure | hard | bare | yes | yes | yes | 5 | 15 s |  |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 27 | 90 s |  |
| hard-terraform-tests | none | hard | bare | yes | yes | yes | 2 | 6 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 6 | 12 s |  |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | **no** | 12 | 70 s | high: TFY-AWS-001 aws_security_group.web |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 28 | 161 s |  |
| implicit-aws-github-oidc | aws | implicit | bare | yes | yes | yes | 28 | 175 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 38 | 136 s |  |
| implicit-azure-sql | azure | implicit | bare | yes | yes | yes | 7 | 36 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 25 | 82 s |  |
| implicit-azure-vm-web | azure | implicit | bare | yes | yes | **no** | 10 | 35 s | high: TFY-AZ-006 azurerm_network_security_rule.ssh |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 25 | 85 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | bare | yes | yes | yes | 7 | 15 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 32 | 189 s |  |
| large-aws-module-extract | aws | large | bare | yes | yes | yes | 8 | 10 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 11 | 21 s |  |
| large-aws-three-tier | aws | large | bare | yes | yes | yes | 21 | 95 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 22 | 132 s | 1 suppression(s) |
| large-azure-aks | azure | large | bare | yes | yes | yes | 27 | 73 s |  |
| large-azure-aks | azure | large | full | yes | yes | yes | 25 | 45 s |  |
| large-gcp-gke | gcp | large | bare | yes | yes | yes | 13 | 69 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 30 | 87 s | 3 suppression(s) |
| repo-aws-dlq | aws | repo | bare | yes | yes | yes | 15 | 34 s |  |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 15 | 36 s |  |
| repo-gcp-staging | gcp | repo | bare | yes | yes | yes | 3 | 8 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 3 | 9 s |  |
| state-aws-count-to-foreach | aws | state | bare | yes | yes | yes | 9 | 68 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 10 | 64 s |  |
| state-aws-split-modules | aws | state | bare | yes | yes | yes | 16 | 53 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 16 | 48 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 8 | 24 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 14 | 44 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 5 | 8 s | state: aws_sqs_queue.worker[0] would be destroyed; aws_sqs_queue.worker[1] would be destroyed; aws_sqs_queue.worker[2] would be destroyed |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 12 | 50 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | **no** | yes | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: aws_sqs_queue.q1: waiting for SQS Queue (http://localhost:4566/000000000000/render-jobs) attributes create: operation error SQS: GetQueueAttributes, exceeded maximum number of attempts, 9, https response error StatusCode: 0, RequestID:… · intent: aws_s3_bucket.b still exists; aws_s3_bucket.render_output is missing; aws_s3_bucket_versioning.b still exists; and 3 more · state: no start state: open /private/tmp/claude-501/s/506894812774/scratchpad/evaltmp/terrafy-eval-20261215-033340/state-implicit-rename-bare-1-start.tfstate: no such file or directory |
| state-implicit-rename | aws | state-implicit | full | yes | **no** | yes | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: aws_sqs_queue.q1: waiting for SQS Queue (http://localhost:4566/000000000000/render-jobs) attributes create: operation error SQS: GetQueueAttributes, exceeded maximum number of attempts, 9, https response error StatusCode: 0, RequestID:… · intent: aws_s3_bucket.b still exists; aws_s3_bucket.render_output is missing; aws_s3_bucket_versioning.b still exists; and 3 more · state: no start state: open /private/tmp/claude-501/s/506894812774/scratchpad/evaltmp/terrafy-eval-20261215-033340/state-implicit-rename-full-1-start.tfstate: no such file or directory |
| state-unmanage-bucket | aws | state | bare | yes | yes | yes | 7 | 14 s |  |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 8 | 35 s |  |
