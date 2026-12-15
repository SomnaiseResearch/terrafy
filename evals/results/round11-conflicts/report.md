# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 02:38. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 23.0 | 104 s | 264k (93%) | 12k | n/a |
| bare | 6 | 6/6 (100%) | 6/6 (100%) | 6/6 (100%) | 3/6 (50%) | 3/6 (50%) | 14.2 | 85 s | 157k (96%) | 11k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| conflict-aws-rds-password | aws | conflict | bare | yes | yes | yes | 14 | 70 s |  |
| conflict-aws-rds-password | aws | conflict | bare | yes | yes | yes | 18 | 95 s |  |
| conflict-aws-rds-password | aws | conflict | bare | yes | yes | yes | 11 | 53 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 15 | 66 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 18 | 78 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 15 | 84 s |  |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | **no** | 3 | 24 s | high: TFY-AWS-001 aws_security_group.web |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | **no** | 28 | 173 s | high: TFY-AWS-001 aws_security_group.web |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | **no** | 11 | 96 s | high: TFY-AWS-001 aws_security_group.web |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 34 | 143 s |  |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 41 | 181 s |  |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 15 | 69 s |  |
