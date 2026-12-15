# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 06:06. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 18.3 | 55 s | 112k (89%) | 5k | n/a |
| bare | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3.7 | 12 s | 15k (79%) | 2k | n/a |

## Differences

The variants passed and failed the same tasks.

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| full | cloud_context | 2 | 2 | aws sts get-caller-identity failed: Unable to locate credentials. You can configure credentials by running "aws configure". / aws sts get-caller-identity failed: Unable to locate credentials. You can configure credentials by running "aws configure". |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| implicit-aws-iam-ecr-push | aws | implicit | bare | yes | yes | yes | 3 | 10 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | bare | yes | yes | yes | 3 | 13 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | bare | yes | yes | yes | 5 | 13 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | full | yes | yes | yes | 19 | 74 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | full | yes | yes | yes | 21 | 61 s |  |
| implicit-aws-iam-ecr-push | aws | implicit | full | yes | yes | yes | 15 | 31 s |  |
