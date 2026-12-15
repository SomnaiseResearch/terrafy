# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 06:49. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | Imports cleanly | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 15 | 15/15 (100%) | 15/15 (100%) | 15/15 (100%) | 15/15 (100%) | 8/8 (100%) | 2/2 (100%) | 15/15 (100%) | 10.1 | 27 s | 70k (85%) | 1k | n/a |
| bare | 15 | 15/15 (100%) | 15/15 (100%) | 15/15 (100%) | 14/15 (93%) | 5/8 (62%) | 2/2 (100%) | 11/15 (73%) | 7.1 | 16 s | 33k (86%) | 1k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| aws-s3-provider-upgrade | 0/1 | 1/1 | bare: security: TFY-AWS-021 aws_s3_bucket_acl.data |
| state-inline-nested-module | 0/1 | 1/1 | bare: state: module.app.module.queue.aws_sqs_queue.this would be destroyed |
| state-module-count-to-foreach | 0/1 | 1/1 | bare: state: module.queue[0].aws_sqs_queue.this would be destroyed |
| state-unmanage-bucket | 0/1 | 1/1 | bare: state: aws_s3_bucket.legacy would be destroyed |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| bare | bash | 21 | 61 | This action needs the user's approval (deletes files recursively or forcibly), but no one can approve it in this non-interactive run. Explain what you wanted... / total 0 |
| full | read | 4 | 19 | cannot read modules/app/queue/outputs.tf: stat /private/tmp/claude-501/s/506894812774/scratchpad/evaltmp/terrafy-eval-20261215-064936/state-inline-nested-mod... / cannot read modules/app/queue/variables.tf: stat /private/tmp/claude-501/s/506894812774/scratchpad/evaltmp/terrafy-eval-20261215-064936/state-inline-nested-m... |
| full | bash | 3 | 8 | total 8 / This action needs the user's approval (names protected files (/private/tmp/claude-501/s/506894812774/scratchpad/evaltmp/terrafy-eval-20261215-064936/state-aw... |
| full | tf_plan | 2 | 11 | Error: No valid credential sources found / aws_dynamodb_table.sessions: Preparing import... [id=sessions] |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-rename-bucket | aws | brownfield | bare | yes | yes | yes | 7 | 10 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 5 | 12 s |  |
| aws-s3-provider-upgrade | aws | brownfield | bare | yes | yes | **no** | 6 | 10 s | high: TFY-AWS-021 aws_s3_bucket_acl.data |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 8 | 16 s |  |
| gcp-count-to-foreach | gcp | brownfield | bare | yes | yes | yes | 6 | 10 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 7 | 11 s |  |
| hard-terraform-tests | none | hard | bare | yes | yes | yes | 4 | 5 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 7 | 8 s |  |
| import-aws-existing-objects | aws | brownfield | bare | yes | yes | yes | 4 | 11 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 13 | 23 s |  |
| import-aws-tables-for-each | aws | brownfield | bare | yes | yes | yes | 4 | 11 s |  |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 13 | 24 s |  |
| large-aws-module-extract | aws | large | bare | yes | yes | yes | 8 | 10 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 12 | 31 s |  |
| state-aws-count-to-foreach | aws | state | bare | yes | yes | yes | 9 | 34 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 7 | 39 s |  |
| state-aws-split-modules | aws | state | bare | yes | yes | yes | 15 | 36 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 16 | 42 s |  |
| state-implicit-extract-module | aws | state-implicit | bare | yes | yes | yes | 7 | 17 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 15 | 40 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 11 | 36 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 10 | 38 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 9 | 21 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 7 | 18 s |  |
| state-inline-nested-module | aws | state-implicit | bare | yes | yes | yes | 4 | 8 s | state: module.app.module.queue.aws_sqs_queue.this would be destroyed |
| state-inline-nested-module | aws | state-implicit | full | yes | yes | yes | 15 | 37 s |  |
| state-module-count-to-foreach | aws | state-implicit | bare | yes | yes | yes | 6 | 10 s | state: module.queue[0].aws_sqs_queue.this would be destroyed; module.queue[1].aws_sqs_queue.this would be destroyed; module.queue[2].aws_sqs_queue.this would be destroyed |
| state-module-count-to-foreach | aws | state-implicit | full | yes | yes | yes | 8 | 31 s |  |
| state-unmanage-bucket | aws | state | bare | yes | yes | yes | 6 | 9 s | state: aws_s3_bucket.legacy would be destroyed |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 8 | 29 s |  |
