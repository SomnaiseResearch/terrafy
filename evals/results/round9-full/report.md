# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 01:42. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | All checks | Deploys (sandbox) | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 32 | 29/32 (91%) | 29/32 (91%) | 29/32 (91%) | 29/32 (91%) | 5/5 (100%) | 29/32 (91%) | 14/14 (100%) | 22.0 | 104 s | 420k (95%) | 12k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 28 | 125 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 17 | 68 s | 1 suppression(s) |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 22 | 83 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 8 | 14 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 9 | 21 s |  |
| aws-s3-secure-logs | aws | greenfield | full | yes | yes | yes | 19 | 93 s |  |
| aws-vpc | aws | greenfield | full | yes | yes | yes | 15 | 57 s |  |
| azure-keyvault-rbac | azure | greenfield | full | yes | yes | yes | 41 | 219 s |  |
| azure-linux-vm | azure | greenfield | full | yes | yes | yes | 13 | 31 s |  |
| azure-storage | azure | greenfield | full | yes | yes | yes | 11 | 31 s |  |
| gcp-bucket | gcp | greenfield | full | **no** | **no** | **no** | 3 | 11 s | agent: deepseek: stream: read tcp [2a00:1e:c184:5601:55cc:d4b9:20af:24d5]:59886->[2600:9000:2715:0:3d00:c8:4:9d02]:443: read: connection reset by peer |
| gcp-cloudrun-public | gcp | conflict | full | **no** | **no** | **no** | 0 | 3 s | agent: deepseek: stream: read tcp [2a00:1e:c184:5601:55cc:d4b9:20af:24d5]:59886->[2600:9000:2715:0:3d00:c8:4:9d02]:443: read: connection reset by peer |
| gcp-cloudsql-private | gcp | greenfield | full | yes | yes | yes | 21 | 52 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 8 | 12 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 31 | 154 s | 1 suppression(s) |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 49 | 185 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 4 | 6 s |  |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 25 | 179 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 44 | 486 s |  |
| implicit-azure-sql | azure | implicit | full | **no** | **no** | **no** | 18 | 97 s | agent: deepseek: stream: read tcp [2a00:1e:c184:5601:55cc:d4b9:20af:24d5]:59654->[2600:9000:2715:0:3d00:c8:4:9d02]:443: read: connection reset by peer |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 32 | 118 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 10 | 24 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 52 | 450 s | 2 suppression(s) |
| large-azure-aks | azure | large | full | yes | yes | yes | 97 | 368 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 45 | 173 s | 2 suppression(s) |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 15 | 29 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 11 | 14 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 10 | 46 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 18 | 55 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 13 | 47 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 10 | 47 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 6 | 29 s |  |
