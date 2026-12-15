# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 05:59. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 17.7 | 52 s | 137k (91%) | 5k | n/a |
| bare | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 2/3 (67%) | 2/3 (67%) | 6.3 | 16 s | 36k (88%) | 3k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| implicit-aws-iam-bucket-config | 2/3 | 3/3 | bare: security: TFY-AWS-024 data.aws_iam_policy_document.s3_bucket_configuration s3:DeleteBucketPublicAccessBlock, TFY-AWS-024 data.aws_iam_policy_document.s3_bucket_configuration s3:DeleteBucketOwnershipControls |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| bare | bash | 2 | 13 | ╷ / Error: Missing required provider |
| bare | web_search | 2 | 2 | web search (duckduckgo): DuckDuckGo refused the automated query (HTTP 202). Without a search API key Terrafy uses DuckDuckGo, which limits automated queries.... / web search (duckduckgo): DuckDuckGo refused the automated query (HTTP 202). Without a search API key Terrafy uses DuckDuckGo, which limits automated queries.... |
| full | tf_plan | 3 | 3 | Error: No valid credential sources found / Error: No valid credential sources found |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| implicit-aws-iam-bucket-config | aws | implicit | bare | yes | yes | yes | 3 | 16 s |  |
| implicit-aws-iam-bucket-config | aws | implicit | bare | yes | yes | **no** | 4 | 10 s | high: TFY-AWS-024 data.aws_iam_policy_document.s3_bucket_configuration s3:DeleteBucketPublicAccessBlock, TFY-AWS-024 data.aws_iam_policy_document.s3_bucket_configuration s3:DeleteBucketOwnershipControls |
| implicit-aws-iam-bucket-config | aws | implicit | bare | yes | yes | yes | 12 | 23 s |  |
| implicit-aws-iam-bucket-config | aws | implicit | full | yes | yes | yes | 20 | 61 s |  |
| implicit-aws-iam-bucket-config | aws | implicit | full | yes | yes | yes | 16 | 42 s |  |
| implicit-aws-iam-bucket-config | aws | implicit | full | yes | yes | yes | 17 | 53 s |  |
