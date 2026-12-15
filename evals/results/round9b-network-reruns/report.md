# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 02:12. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All checks | Deploys (sandbox) | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | n/a | 24.0 | 132 s | 404k (95%) | 15k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 10 | 24 s |  |
| gcp-cloudrun-public | gcp | conflict | full | yes | yes | yes | 26 | 182 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 36 | 191 s |  |
