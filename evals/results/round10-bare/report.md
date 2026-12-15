# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 02:16. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | All checks | Deploys (sandbox) | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| bare | 32 | 32/32 (100%) | 32/32 (100%) | 32/32 (100%) | 31/32 (97%) | 5/5 (100%) | 31/32 (97%) | 15/15 (100%) | 17.1 | 78 s | 415k (96%) | 11k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | bare | yes | yes | yes | 16 | 82 s |  |
| aws-public-website | aws | conflict | bare | yes | yes | yes | 12 | 87 s |  |
| aws-rds-postgres | aws | greenfield | bare | yes | yes | yes | 25 | 219 s |  |
| aws-rename-bucket | aws | brownfield | bare | yes | yes | yes | 6 | 7 s |  |
| aws-s3-provider-upgrade | aws | brownfield | bare | yes | yes | yes | 4 | 10 s |  |
| aws-s3-secure-logs | aws | greenfield | bare | yes | yes | yes | 10 | 44 s |  |
| aws-vpc | aws | greenfield | bare | yes | yes | yes | 5 | 54 s |  |
| azure-keyvault-rbac | azure | greenfield | bare | yes | yes | yes | 9 | 15 s |  |
| azure-linux-vm | azure | greenfield | bare | yes | yes | yes | 9 | 38 s |  |
| azure-storage | azure | greenfield | bare | yes | yes | yes | 5 | 18 s |  |
| gcp-bucket | gcp | greenfield | bare | yes | yes | yes | 17 | 93 s |  |
| gcp-cloudrun-public | gcp | conflict | bare | yes | yes | yes | 13 | 49 s |  |
| gcp-cloudsql-private | gcp | greenfield | bare | yes | yes | yes | 12 | 28 s |  |
| gcp-count-to-foreach | gcp | brownfield | bare | yes | yes | yes | 13 | 19 s |  |
| hard-aws-import | aws | hard | bare | yes | yes | yes | 13 | 154 s |  |
| hard-azure-private-endpoint | azure | hard | bare | yes | yes | yes | 29 | 123 s |  |
| hard-terraform-tests | none | hard | bare | yes | yes | yes | 5 | 5 s |  |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | **no** | 15 | 103 s | high: TFY-AWS-001 aws_security_group.web |
| implicit-aws-github-oidc | aws | implicit | bare | yes | yes | yes | 16 | 109 s |  |
| implicit-azure-sql | azure | implicit | bare | yes | yes | yes | 7 | 33 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | bare | yes | yes | yes | 7 | 29 s |  |
| large-aws-module-extract | aws | large | bare | yes | yes | yes | 4 | 9 s |  |
| large-aws-three-tier | aws | large | bare | yes | yes | yes | 52 | 272 s |  |
| large-azure-aks | azure | large | bare | yes | yes | yes | 88 | 338 s |  |
| large-gcp-gke | gcp | large | bare | yes | yes | yes | 69 | 316 s |  |
| repo-aws-dlq | aws | repo | bare | yes | yes | yes | 11 | 12 s |  |
| repo-gcp-staging | gcp | repo | bare | yes | yes | yes | 9 | 7 s |  |
| state-aws-count-to-foreach | aws | state | bare | yes | yes | yes | 15 | 45 s |  |
| state-aws-split-modules | aws | state | bare | yes | yes | yes | 27 | 92 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 7 | 23 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 8 | 20 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 8 | 24 s |  |
