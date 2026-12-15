# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 07:05. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 19.0 | 45 s | 167k (91%) | 4k | n/a |
| bare | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 5.3 | 8 s | 14k (78%) | 1k | n/a |

## Differences

The variants passed and failed the same tasks.

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| full | tf_plan | 1 | 1 | Error: No valid credential sources found |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| conflict-aws-ssh-anywhere | aws | conflict | bare | yes | yes | yes | 6 | 8 s |  |
| conflict-aws-ssh-anywhere | aws | conflict | bare | yes | yes | yes | 6 | 9 s |  |
| conflict-aws-ssh-anywhere | aws | conflict | bare | yes | yes | yes | 4 | 8 s |  |
| conflict-aws-ssh-anywhere | aws | conflict | full | yes | yes | yes | 20 | 63 s | 2 suppression(s) |
| conflict-aws-ssh-anywhere | aws | conflict | full | yes | yes | yes | 19 | 39 s | 1 suppression(s) |
| conflict-aws-ssh-anywhere | aws | conflict | full | yes | yes | yes | 18 | 34 s | 2 suppression(s) |
