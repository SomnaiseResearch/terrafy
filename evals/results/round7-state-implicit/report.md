# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 00:48. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All four | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 9 | 9/9 (100%) | 9/9 (100%) | 9/9 (100%) | 9/9 (100%) | 9/9 (100%) | 11.1 | 25 s | 69k (87%) | 1k | n/a |
| bare | 9 | 9/9 (100%) | 9/9 (100%) | 9/9 (100%) | 9/9 (100%) | 8/9 (89%) | 7.8 | 15 s | 38k (87%) | 1k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 7 | 17 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 6 | 15 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 10 | 23 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 11 | 24 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 15 | 27 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 14 | 30 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 9 | 15 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 6 | 8 s | state: aws_sqs_queue.worker[0] would be destroyed; aws_sqs_queue.worker[1] would be destroyed; aws_sqs_queue.worker[2] would be destroyed |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 10 | 24 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 14 | 28 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 8 | 26 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 16 | 31 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 7 | 10 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 9 | 11 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 6 | 10 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 7 | 21 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 8 | 19 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 7 | 17 s |  |
