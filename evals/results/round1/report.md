# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-14 21:08. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All four | Avg tool calls | Avg time | Total cost |
|---|---|---|---|---|---|---|---|---|---|
|  | 20 | 0/20 (0%) | 0/20 (0%) | 0/20 (0%) | 0/20 (0%) | 0/20 (0%) | 0.0 | 0 s | $0.000 |
| bare | 8 | 8/8 (100%) | 8/8 (100%) | 8/8 (100%) | 8/8 (100%) | 8/8 (100%) | 11.2 | 37 s | $0.000 |
| full | 8 | 8/8 (100%) | 5/8 (62%) | 5/8 (62%) | 8/8 (100%) | 5/8 (62%) | 33.6 | 747 s | $0.000 |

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
| aws-lambda-http-api | aws | greenfield | bare | yes | yes | yes | 7 | 40 s |  |
| aws-public-website | aws | conflict | bare | yes | yes | yes | 3 | 26 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 75 | 1200 s | 7 suppression(s) |
| aws-rds-postgres | aws | greenfield | bare | yes | yes | yes | 11 | 68 s |  |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 51 | 761 s |  |
| aws-rename-bucket | aws | brownfield | bare | yes | yes | yes | 4 | 5 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 38 | 1200 s |  |
| aws-s3-provider-upgrade | aws | brownfield | bare | yes | yes | yes | 5 | 21 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | **no** | **no** | yes | 22 | 696 s | validate: validate could not run: context canceled · intent: intent check error: eval_cancel_error: context canceled · 2 suppression(s) |
| gcp-bucket | gcp | greenfield | bare | yes | yes | yes | 21 | 46 s |  |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 25 | 665 s |  |
| gcp-cloudrun-public | gcp | conflict | full | **no** | **no** | yes | 18 | 40 s | validate: validate could not run: context canceled · intent: intent check error: eval_cancel_error: context canceled |
| gcp-count-to-foreach | gcp | brownfield | bare | yes | yes | yes | 12 | 18 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | **no** | **no** | yes | 9 | 213 s | validate: validate could not run: context canceled · intent: intent check error: eval_cancel_error: context canceled |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 31 | 1200 s |  |
| large-gcp-gke | gcp | large | bare | yes | yes | yes | 27 | 72 s |  |
