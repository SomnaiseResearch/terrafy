# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 04:17. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 23.8 | 83 s | 378k (94%) | 12k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| hard-aws-import | aws | hard | full | yes | yes | yes | 16 | 31 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 15 | 31 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 45 | 211 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 28 | 124 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 12 | 32 s | 1 suppression(s) |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 27 | 69 s |  |
