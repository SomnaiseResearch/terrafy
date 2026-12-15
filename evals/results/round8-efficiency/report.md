# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 01:24. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 11 | 11/11 (100%) | 11/11 (100%) | 11/11 (100%) | 11/11 (100%) | 11/11 (100%) | 49.3 | 176 s | 1500k (96%) | 30k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| hard-aws-import | aws | hard | full | yes | yes | yes | 35 | 72 s | 1 suppression(s) |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 16 | 53 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 7 | 7 s |  |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 70 | 215 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 51 | 194 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 61 | 321 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 35 | 120 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 13 | 35 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 67 | 337 s | 3 suppression(s) |
| large-azure-aks | azure | large | full | yes | yes | yes | 75 | 282 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 112 | 302 s | 2 suppression(s) |
