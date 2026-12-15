# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 06:46. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Imports cleanly | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 13.3 | 25 s | 93k (87%) | 1k | n/a |
| bare | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 8.3 | 18 s | 34k (83%) | 1k | n/a |

## Differences

The variants passed and failed the same tasks.

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| bare | bash | 4 | 42 | Not run: it reaches outside the project (/Users/lukasbuck/.terraform.d), which needs the user's approval, and no one can approve it in this non-interactive r... / This action needs the user's approval (deletes files recursively or forcibly), but no one can approve it in this non-interactive run. Explain what you wanted... |
| full | bash | 2 | 12 | This action needs the user's approval (deletes files recursively or forcibly), but no one can approve it in this non-interactive run. Explain what you wanted... / Not run: it reaches outside the project (/Users/lukasbuck/.aws/config), which needs the user's approval, and no one can approve it in this non-interactive ru... |
| full | tf_plan | 2 | 8 | aws_cloudwatch_log_group.app_orders: Preparing import... [id=/app/orders] / aws_cloudwatch_log_group.app_orders: Preparing import... [id=/app/orders] |
| full | cloud_context | 1 | 5 | aws cloudcontrol list-resources failed: An error occurred (UnsupportedActionException) when calling the ListResources operation: ListResources is not support... |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| import-aws-existing-objects | aws | brownfield | bare | yes | yes | yes | 9 | 13 s |  |
| import-aws-existing-objects | aws | brownfield | bare | yes | yes | yes | 8 | 15 s |  |
| import-aws-existing-objects | aws | brownfield | bare | yes | yes | yes | 12 | 28 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 19 | 26 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 14 | 26 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 12 | 19 s |  |
| import-aws-tables-for-each | aws | brownfield | bare | yes | yes | yes | 6 | 13 s |  |
| import-aws-tables-for-each | aws | brownfield | bare | yes | yes | yes | 8 | 18 s |  |
| import-aws-tables-for-each | aws | brownfield | bare | yes | yes | yes | 7 | 18 s |  |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 11 | 31 s |  |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 12 | 24 s |  |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 12 | 26 s |  |
