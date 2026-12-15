# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 05:00. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 8.7 | 27 s | 81k (87%) | 1k | n/a |
| bare | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 2/3 (67%) | 2/3 (67%) | 8.3 | 21 s | 47k (89%) | 2k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| state-inline-nested-module | 2/3 | 3/3 | bare: state: module.app.module.queue.aws_sqs_queue.this would be destroyed |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| bare | bash | 15 | 19 | Not allowed: blocked: /private/tmp/claude-501/s/506894812774/scratchpad/evaltmp/terrafy-eval-20261215-045757/state-inline-nested-module-bare-1/terraform.tfst... / This action needs the user's approval, but no one can approve it in this non-interactive run. Explain what you wanted to do instead. (Delete nested module an... |
| full | bash | 3 | 3 | This action needs the user's approval, but no one can approve it in this non-interactive run. Explain what you wanted to do instead. (Delete modules/app/queu... / This action needs the user's approval, but no one can approve it in this non-interactive run. Explain what you wanted to do instead. (Delete nested queue mod... |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| state-inline-nested-module | aws | state-implicit | bare | yes | yes | yes | 5 | 14 s | state: module.app.module.queue.aws_sqs_queue.this would be destroyed |
| state-inline-nested-module | aws | state-implicit | bare | yes | yes | yes | 13 | 28 s |  |
| state-inline-nested-module | aws | state-implicit | bare | yes | yes | yes | 7 | 20 s |  |
| state-inline-nested-module | aws | state-implicit | full | yes | yes | yes | 6 | 25 s |  |
| state-inline-nested-module | aws | state-implicit | full | yes | yes | yes | 10 | 27 s |  |
| state-inline-nested-module | aws | state-implicit | full | yes | yes | yes | 10 | 29 s |  |
