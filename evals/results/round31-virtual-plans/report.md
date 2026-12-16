# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-16 12:38. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 11 | 11/11 (100%) | 11/11 (100%) | 11/11 (100%) | 11/11 (100%) | 8/8 (100%) | 11/11 (100%) | 9.1 | 29 s | 78k (85%) | 1k | n/a |

## Tool errors

| Variant | Tool | Errors | Calls | Example |
|---|---|---|---|---|
| full | bash | 3 | 10 | This action needs the user's approval (names protected files (/var/folders/7_/jgfykr3d5b12qrh10lvz_l000000gn/T/terrafy-eval-20261216-123839/state-aws-count-t... / fatal: not a git repository (or any of the parent directories): .git |
| full | tf_diff | 1 | 10 | init failed: Unreadable module directory: Unable to evaluate directory symlink: lstat .terrafy-base/modules/app/queue: no such file or directory |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 9 | 22 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 5 | 9 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 12 | 25 s |  |
| state-aws-count-to-foreach | aws | state | full | yes | yes | yes | 7 | 37 s |  |
| state-aws-split-modules | aws | state | full | yes | yes | yes | 16 | 53 s |  |
| state-implicit-extract-module | aws | state-implicit | full | yes | yes | yes | 12 | 42 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 6 | 22 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 7 | 22 s |  |
| state-inline-nested-module | aws | state-implicit | full | yes | yes | yes | 9 | 32 s |  |
| state-module-count-to-foreach | aws | state-implicit | full | yes | yes | yes | 9 | 34 s |  |
| state-unmanage-bucket | aws | state | full | yes | yes | yes | 8 | 23 s |  |
