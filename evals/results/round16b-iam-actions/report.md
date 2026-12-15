# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 04:17. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 28.3 | 125 s | 328k (92%) | 17k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 24 | 120 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 32 | 135 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 29 | 120 s |  |
