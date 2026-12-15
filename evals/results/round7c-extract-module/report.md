# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 01:16. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All four | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 5 | 5/5 (100%) | 5/5 (100%) | 5/5 (100%) | 5/5 (100%) | 5/5 (100%) | 14.6 | 59 s | 83k (88%) | 2k | n/a |
| bare | 5 | 5/5 (100%) | 5/5 (100%) | 5/5 (100%) | 5/5 (100%) | 5/5 (100%) | 9.8 | 25 s | 50k (90%) | 2k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 10 | 22 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 7 | 27 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 12 | 28 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 9 | 24 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 11 | 27 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 15 | 63 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 12 | 53 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 17 | 67 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 15 | 60 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 14 | 50 s |  |
