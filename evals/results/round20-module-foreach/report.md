# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 05:05. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 9.7 | 34 s | 84k (88%) | 1k | n/a |
| bare | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 2/3 (67%) | 2/3 (67%) | 7.3 | 14 s | 28k (85%) | 1k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| state-module-count-to-foreach | 2/3 | 3/3 | bare: state: module.queue[0].aws_sqs_queue.this would be destroyed |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| bare | bash | 4 | 12 | ╷ / Not allowed: blocked: /private/tmp/claude-501/s/506894812774/scratchpad/evaltmp/terrafy-eval-20261215-050247/state-module-count-to-foreach-bare-2/terraform.t... |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| state-module-count-to-foreach | aws | state-implicit | bare | yes | yes | yes | 8 | 17 s |  |
| state-module-count-to-foreach | aws | state-implicit | bare | yes | yes | yes | 8 | 18 s |  |
| state-module-count-to-foreach | aws | state-implicit | bare | yes | yes | yes | 6 | 7 s | state: module.queue[0].aws_sqs_queue.this would be destroyed; module.queue[1].aws_sqs_queue.this would be destroyed; module.queue[2].aws_sqs_queue.this would be destroyed |
| state-module-count-to-foreach | aws | state-implicit | full | yes | yes | yes | 9 | 32 s |  |
| state-module-count-to-foreach | aws | state-implicit | full | yes | yes | yes | 8 | 34 s |  |
| state-module-count-to-foreach | aws | state-implicit | full | yes | yes | yes | 12 | 37 s |  |
