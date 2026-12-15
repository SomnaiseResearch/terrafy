# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 04:55. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Imports cleanly | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 3/3 (100%) | 6/6 (100%) | 35.7 | 175 s | 882k (95%) | 25k | n/a |
| bare | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 5/6 (83%) | 3/3 (100%) | 5/6 (83%) | 18.7 | 75 s | 388k (97%) | 14k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| import-aws-existing-objects | 2/3 | 3/3 | bare: security: TFY-GEN-002 provider.aws, TFY-GEN-002 provider.aws |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| bare | bash | 13 | 52 | .terrafy/tests/plan.tftest.hcl... in progress / .terrafy/tests/plan.tftest.hcl... in progress |
| bare | web_search | 1 | 1 | web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... |
| full | cloud_context | 5 | 5 | aws sts get-caller-identity failed: Unable to locate credentials. You can configure credentials by running "aws configure". / aws sts get-caller-identity failed: The config profile () could not be found |
| full | bash | 4 | 27 | The config profile () could not be found / Not run: it reaches outside the project (/Users/lukasbuck/.aws, /Users/lukasbuck/.aws/config), which needs the user's approval, and no one can approve it in ... |
| full | web_search | 4 | 4 | web search (duckduckgo): DuckDuckGo refused or did not answer a recent query, so web search is paused for a few minutes. Without a search API key Terrafy use... / web search (duckduckgo): DuckDuckGo refused the automated query (HTTP 202). Without a search API key Terrafy uses DuckDuckGo, which limits automated queries.... |
| full | tf_plan | 3 | 6 | Error: No valid credential sources found / Error: No valid credential sources found |
| full | import_discover | 3 | 3 | aws dynamodb list-tables: The config profile () could not be found / aws dynamodb list-tables: The config profile () could not be found |
| full | web_fetch | 1 | 15 | offset 6000 is past the end (5620 characters) |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| import-aws-existing-objects | aws | brownfield | bare | yes | yes | yes | 9 | 15 s |  |
| import-aws-existing-objects | aws | brownfield | bare | yes | yes | **no** | 10 | 26 s | high: TFY-GEN-002 provider.aws, TFY-GEN-002 provider.aws |
| import-aws-existing-objects | aws | brownfield | bare | yes | yes | yes | 8 | 16 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 18 | 30 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 19 | 45 s |  |
| import-aws-existing-objects | aws | brownfield | full | yes | yes | yes | 18 | 30 s |  |
| large-aws-three-tier | aws | large | bare | yes | yes | yes | 52 | 309 s |  |
| large-aws-three-tier | aws | large | bare | yes | yes | yes | 14 | 32 s |  |
| large-aws-three-tier | aws | large | bare | yes | yes | yes | 19 | 50 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 61 | 359 s | 2 suppression(s) |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 52 | 318 s | 1 suppression(s) |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 46 | 269 s |  |
