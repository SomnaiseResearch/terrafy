# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 00:21. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All four | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 9.0 | 16 s | 59k (85%) | 1k | n/a |
| bare | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 10.3 | 10 s | 33k (86%) | 1k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| repo-aws-dlq | aws | repo | bare | yes | yes | yes | 9 | 10 s |  |
| repo-aws-dlq | aws | repo | bare | yes | yes | yes | 10 | 12 s |  |
| repo-aws-dlq | aws | repo | bare | yes | yes | yes | 13 | 14 s |  |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 15 | 29 s |  |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 18 | 35 s |  |
| repo-aws-dlq | aws | repo | full | yes | yes | yes | 6 | 10 s |  |
| repo-gcp-staging | gcp | repo | bare | yes | yes | yes | 9 | 7 s |  |
| repo-gcp-staging | gcp | repo | bare | yes | yes | yes | 10 | 8 s |  |
| repo-gcp-staging | gcp | repo | bare | yes | yes | yes | 11 | 10 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 8 | 7 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 4 | 7 s |  |
| repo-gcp-staging | gcp | repo | full | yes | yes | yes | 3 | 6 s |  |
