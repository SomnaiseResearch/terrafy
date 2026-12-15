# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 04:01. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 1 | 1/1 (100%) | 1/1 (100%) | 1/1 (100%) | 1/1 (100%) | 1/1 (100%) | 1/1 (100%) | 8.0 | 39 s | 87k (88%) | 1k | n/a |
| bare | 1 | 1/1 (100%) | 1/1 (100%) | 1/1 (100%) | 1/1 (100%) | 1/1 (100%) | 1/1 (100%) | 9.0 | 21 s | 34k (87%) | 2k | n/a |

## Differences

The variants passed and failed the same tasks.

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 9 | 21 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 8 | 39 s |  |
