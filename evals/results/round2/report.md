# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-14 21:47. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All four | Avg tool calls | Avg time | Total cost |
|---|---|---|---|---|---|---|---|---|---|
| full | 10 | 10/10 (100%) | 6/10 (60%) | 6/10 (60%) | 10/10 (100%) | 6/10 (60%) | 33.8 | 243 s | $0.000 |
| bare | 11 | 11/11 (100%) | 11/11 (100%) | 11/11 (100%) | 11/11 (100%) | 11/11 (100%) | 9.7 | 39 s | $0.000 |
|  | 29 | 0/29 (0%) | 0/29 (0%) | 0/29 (0%) | 0/29 (0%) | 0/29 (0%) | 0.0 | 0 s | $0.000 |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
|  |  |  |  | **no** | **no** | **no** | 0 | 0 s |  |
| aws-lambda-http-api | aws | greenfield | bare | yes | yes | yes | 19 | 69 s |  |
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 66 | 450 s |  |
| aws-public-website | aws | conflict | bare | yes | yes | yes | 7 | 26 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 71 | 523 s | 5 suppression(s) |
| aws-rds-postgres | aws | greenfield | bare | yes | yes | yes | 22 | 111 s |  |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 38 | 404 s |  |
| aws-rename-bucket | aws | brownfield | bare | yes | yes | yes | 8 | 23 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 18 | 59 s | 2 suppression(s) |
| aws-s3-provider-upgrade | aws | brownfield | bare | yes | yes | yes | 4 | 22 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | yes | 26 | 47 s | 2 suppression(s) |
| aws-s3-secure-logs | aws | greenfield | bare | yes | yes | yes | 9 | 46 s |  |
| aws-s3-secure-logs | aws | greenfield | full | **no** | **no** | yes | 45 | 441 s | validate: validate could not run: context canceled · intent: intent check error: eval_cancel_error: context canceled |
| azure-keyvault-rbac | azure | greenfield | bare | yes | yes | yes | 4 | 18 s |  |
| azure-keyvault-rbac | azure | greenfield | full | **no** | **no** | yes | 19 | 239 s | validate: validate could not run: context canceled · intent: intent check error: eval_cancel_error: context canceled |
| azure-linux-vm | azure | greenfield | bare | yes | yes | yes | 5 | 32 s |  |
| azure-linux-vm | azure | greenfield | full | **no** | **no** | yes | 27 | 197 s | validate: validate could not run: context canceled · intent: intent check error: eval_cancel_error: context canceled |
| azure-storage | azure | greenfield | bare | yes | yes | yes | 4 | 14 s |  |
| azure-storage | azure | greenfield | full | **no** | **no** | yes | 18 | 52 s | validate: validate could not run: context canceled · intent: intent check error: eval_cancel_error: context canceled |
| gcp-bucket | gcp | greenfield | bare | yes | yes | yes | 14 | 39 s |  |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 10 | 14 s |  |
| gcp-cloudsql-private | gcp | greenfield | bare | yes | yes | yes | 11 | 29 s |  |
