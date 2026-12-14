# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 00:36. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All four | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 17.0 | 40 s | 87k (88%) | 4k | n/a |
| bare | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 17.5 | 43 s | 144k (94%) | 6k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| state-aws-count-to-foreach | aws | state | bare | yes | yes | yes | 19 | 53 s |  |
| state-aws-count-to-foreach | aws | state | bare | yes | yes | yes | 10 | 41 s |  |
| state-aws-count-to-foreach | aws | state | bare | yes | yes | yes | 19 | 46 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 20 | 42 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 11 | 35 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 14 | 40 s |  |
| state-aws-split-modules | aws | state | bare | yes | yes | yes | 17 | 41 s |  |
| state-aws-split-modules | aws | state | bare | yes | yes | yes | 21 | 39 s |  |
| state-aws-split-modules | aws | state | bare | yes | yes | yes | 19 | 40 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 21 | 41 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 18 | 36 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 18 | 43 s |  |
