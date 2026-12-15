# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 06:04. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Imports cleanly | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 20.3 | 34 s | 160k (91%) | 3k | n/a |
| bare | 3 | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 3/3 (100%) | 8.0 | 14 s | 35k (83%) | 1k | n/a |

## Differences

The variants passed and failed the same tasks.

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| bare | bash | 7 | 22 | Not run: it reaches outside the project (/Users/lukasbuck/.aws), which needs the user's approval, and no one can approve it in this non-interactive run. Work... / Not run: it reaches outside the project (/Users/lukasbuck/.aws/config), which needs the user's approval, and no one can approve it in this non-interactive ru... |
| full | bash | 4 | 14 | Not run: it reaches outside the project (/Users/lukasbuck/.aws), which needs the user's approval, and no one can approve it in this non-interactive run. Work... / total 0 |
| full | cloud_context | 4 | 4 | aws sts get-caller-identity failed: The config profile () could not be found / aws sts get-caller-identity failed: The config profile () could not be found |
| full | import_discover | 3 | 3 | aws dynamodb list-tables: The config profile () could not be found / aws dynamodb list-tables: The config profile () could not be found |
| full | tf_docs | 1 | 3 | not found in the registry: /v2/providers/terraform.io/language?include=provider-versions |
| full | web_search | 1 | 1 | web search (duckduckgo): DuckDuckGo refused the automated query (HTTP 202). Without a search API key Terrafy uses DuckDuckGo, which limits automated queries.... |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| import-aws-tables-for-each | aws | brownfield | bare | yes | yes | yes | 11 | 16 s |  |
| import-aws-tables-for-each | aws | brownfield | bare | yes | yes | yes | 5 | 11 s |  |
| import-aws-tables-for-each | aws | brownfield | bare | yes | yes | yes | 8 | 15 s |  |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 18 | 28 s |  |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 23 | 42 s |  |
| import-aws-tables-for-each | aws | brownfield | full | yes | yes | yes | 20 | 32 s |  |
