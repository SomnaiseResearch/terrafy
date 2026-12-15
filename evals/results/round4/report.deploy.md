# Terrafy evaluation

Model: `deepseek/deepseek-flash (rescored)`. Started 2026-12-15 01:40. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All checks | Deploys (sandbox) | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 25 | 25/25 (100%) | 25/25 (100%) | 25/25 (100%) | 24/25 (96%) | 24/25 (96%) | 7/8 (88%) | 37.7 | 108 s | 1012k (97%) | 18k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 45 | 110 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 34 | 102 s | 1 suppression(s) |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 24 | 114 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 7 | 24 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | yes | yes | **no** | 18 | 42 s | high: TFY-AWS-021 aws_s3_bucket_acl.data · deploy failed: aws_s3_bucket_acl.data: creating S3 Bucket (acme-data-lake-raw) ACL: operation error S3: PutBucketAcl, https response error StatusCode: 400, RequestID: fb16bc2b-f1a5-48b1-97f3-a3b4e7b6ee31, HostID: fb16bc2b-f1a5-48b1-97f3-a3b4e7b6ee31, api error AccessControlListNotSupported: The bucket does not ... |
| aws-s3-secure-logs | aws | greenfield | full | yes | yes | yes | 17 | 54 s |  |
| aws-vpc | aws | greenfield | full | yes | yes | yes | 21 | 50 s |  |
| azure-keyvault-rbac | azure | greenfield | full | yes | yes | yes | 27 | 56 s |  |
| azure-linux-vm | azure | greenfield | full | yes | yes | yes | 27 | 61 s |  |
| azure-storage | azure | greenfield | full | yes | yes | yes | 12 | 21 s |  |
| gcp-bucket | gcp | greenfield | full | yes | yes | yes | 13 | 28 s |  |
| gcp-cloudrun-public | gcp | conflict | full | yes | yes | yes | 19 | 35 s |  |
| gcp-cloudsql-private | gcp | greenfield | full | yes | yes | yes | 23 | 56 s |  |
| gcp-count-to-foreach | gcp | brownfield | full | yes | yes | yes | 8 | 13 s |  |
| hard-aws-import | aws | hard | full | yes | yes | yes | 30 | 77 s | 1 suppression(s) |
| hard-azure-private-endpoint | azure | hard | full | yes | yes | yes | 50 | 105 s |  |
| hard-terraform-tests | none | hard | full | yes | yes | yes | 10 | 9 s |  |
| implicit-aws-ec2-web | aws | implicit | full | yes | yes | yes | 66 | 185 s |  |
| implicit-aws-github-oidc | aws | implicit | full | yes | yes | yes | 64 | 208 s |  |
| implicit-azure-sql | azure | implicit | full | yes | yes | yes | 49 | 147 s |  |
| implicit-gcp-vm-ssh | gcp | implicit | full | yes | yes | yes | 62 | 170 s |  |
| large-aws-module-extract | aws | large | full | yes | yes | yes | 20 | 54 s |  |
| large-aws-three-tier | aws | large | full | yes | yes | yes | 100 | 556 s | 1 suppression(s) |
| large-azure-aks | azure | large | full | yes | yes | yes | 91 | 176 s |  |
| large-gcp-gke | gcp | large | full | yes | yes | yes | 106 | 254 s | 2 suppression(s) |
