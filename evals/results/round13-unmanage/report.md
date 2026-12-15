# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 03:21. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 8.0 | 31 s | 62k (86%) | 0k | n/a |
| bare | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 7.7 | 14 s | 28k (85%) | 2k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| state-unmanage-bucket | aws | state | bare | yes | yes | yes | 8 | 12 s |  |
| state-unmanage-bucket | aws | state | bare | yes | yes | yes | 7 | 14 s |  |
| state-unmanage-bucket | aws | state | bare | yes | yes | yes | 8 | 15 s |  |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 7 | 30 s |  |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 9 | 33 s |  |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 8 | 30 s |  |
