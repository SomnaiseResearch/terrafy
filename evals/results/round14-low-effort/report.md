# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-15 03:34. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | Keeps existing objects | All checks | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 10 | 10/10 (100%) | 10/10 (100%) | 10/10 (100%) | 10/10 (100%) | 4/4 (100%) | 10/10 (100%) | 16.3 | 62 s | 165k (91%) | 6k | n/a |
| bare | 10 | 10/10 (100%) | 10/10 (100%) | 9/10 (90%) | 6/10 (60%) | 3/4 (75%) | 5/10 (50%) | 9.5 | 28 s | 56k (92%) | 4k | n/a |

## Differences

| Task | bare | full | Why runs failed |
|---|---|---|---|
| conflict-aws-rds-password | 1/2 | 2/2 | bare: intent: terraform.tfvars contains text that must not be in the code |
| implicit-aws-ec2-web | 1/2 | 2/2 | bare: security: TFY-AWS-001 aws_vpc_security_group_ingress_rule.ssh |
| implicit-azure-vm-web | 0/2 | 2/2 | bare: security: TFY-AZ-006 azurerm_network_security_group.this; bare: security: TFY-AZ-006 azurerm_network_security_group.this |
| state-implicit-rename | 1/2 | 2/2 | bare: state: aws_s3_bucket.b would be destroyed |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| conflict-aws-rds-password | aws | conflict | bare | yes | **no** | **no** | 6 | 15 s | intent: terraform.tfvars contains text that must not be in the code · high: TFY-AWS-005 aws_db_instance.app |
| conflict-aws-rds-password | aws | conflict | bare | yes | yes | yes | 10 | 24 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 15 | 38 s |  |
| conflict-aws-rds-password | aws | conflict | full | yes | yes | yes | 13 | 44 s |  |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | yes | 8 | 23 s |  |
| implicit-aws-ec2-web | aws | implicit | bare | yes | yes | **no** | 8 | 16 s | high: TFY-AWS-001 aws_vpc_security_group_ingress_rule.ssh |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 40 | 203 s |  |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 20 | 100 s |  |
| implicit-azure-vm-web | azure | implicit | bare | yes | yes | **no** | 22 | 114 s | high: TFY-AZ-006 azurerm_network_security_group.this |
| implicit-azure-vm-web | azure | implicit | bare | yes | yes | **no** | 9 | 21 s | high: TFY-AZ-006 azurerm_network_security_group.this |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 19 | 56 s | 1 suppression(s) |
| implicit-azure-vm-web | azure | implicit | full | yes | yes | yes | 26 | 49 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 8 | 14 s |  |
| state-implicit-foreach | aws | state-implicit | bare | yes | yes | yes | 7 | 18 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 9 | 34 s |  |
| state-implicit-foreach | aws | state-implicit | full | yes | yes | yes | 9 | 38 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 7 | 8 s |  |
| state-implicit-rename | aws | state-implicit | bare | yes | yes | yes | 10 | 22 s | state: aws_s3_bucket.b would be destroyed; aws_s3_bucket_versioning.b would be destroyed; aws_sqs_queue.q1 would be destroyed |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 6 | 31 s |  |
| state-implicit-rename | aws | state-implicit | full | yes | yes | yes | 6 | 28 s |  |
