# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 01:05. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All four | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 15 | 10/15 (67%) | 10/15 (67%) | 10/15 (67%) | 10/15 (67%) | 10/15 (67%) | 6.2 | 15 s | 46k (87%) | 0k | n/a |
| bare | 15 | 10/15 (67%) | 10/15 (67%) | 10/15 (67%) | 10/15 (67%) | 10/15 (67%) | 5.9 | 11 s | 29k (88%) | 1k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| state-implicit-extract-module | aws | state-implicit | bare | **no** | **no** | **no** | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: apply: exit code 1 |
| state-implicit-extract-module | aws | state-implicit | bare | **no** | **no** | **no** | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: apply: exit code 1 |
| state-implicit-extract-module | aws | state-implicit | bare | **no** | **no** | **no** | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: apply: exit code 1 |
| state-implicit-extract-module | aws | state-implicit | bare | **no** | **no** | **no** | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: apply: exit code 1 |
| state-implicit-extract-module | aws | state-implicit | bare | **no** | **no** | **no** | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: apply: exit code 1 |
| state-implicit-extract-module | aws | state-implicit | full | **no** | **no** | **no** | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: apply: exit code 1 |
| state-implicit-extract-module | aws | state-implicit | full | **no** | **no** | **no** | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: apply: exit code 1 |
| state-implicit-extract-module | aws | state-implicit | full | **no** | **no** | **no** | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: apply: exit code 1 |
| state-implicit-extract-module | aws | state-implicit | full | **no** | **no** | **no** | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: apply: exit code 1 |
| state-implicit-extract-module | aws | state-implicit | full | **no** | **no** | **no** | 0 | 0 s | agent: state setup: the start files do not deploy in the floci sandbox: apply: exit code 1 |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 7 | 16 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 9 | 12 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 7 | 11 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 9 | 27 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 11 | 17 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 11 | 28 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 12 | 29 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 9 | 27 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 8 | 23 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 11 | 27 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 6 | 18 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 14 | 25 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 11 | 27 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 7 | 11 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 8 | 7 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 9 | 21 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 10 | 22 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 7 | 14 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 7 | 14 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 9 | 21 s |  |
