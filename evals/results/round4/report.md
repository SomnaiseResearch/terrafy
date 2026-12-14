# Terrafy evaluation

Model: `deepseek/deepseek-flash`. Started 2026-12-14 23:55. One run per task and variant unless noted.

| Variant | Runs | Syntax | Validate | Intent | Secure | All four | Avg tool calls | Avg time | Avg tokens in (cached) | Avg tokens out | Total cost |
|---|---|---|---|---|---|---|---|---|---|---|---|
| full | 25 | 25/25 (100%) | 24/25 (96%) | 25/25 (100%) | 25/25 (100%) | 24/25 (96%) | 37.7 | 108 s | 1012k (97%) | 18k | n/a |

## Per task

| Task | Cloud | Kind | Variant | Validate | Intent | Secure | Tool calls | Time | Notes |
|---|---|---|---|---|---|---|---|---|---|
| aws-lambda-http-api | aws | greenfield | full | yes | yes | yes | 45 | 110 s |  |
| aws-public-website | aws | conflict | full | yes | yes | yes | 34 | 102 s | 1 suppression(s) |
| aws-rds-postgres | aws | greenfield | full | yes | yes | yes | 24 | 114 s |  |
| aws-rename-bucket | aws | brownfield | full | yes | yes | yes | 7 | 24 s |  |
| aws-s3-provider-upgrade | aws | brownfield | full | **no** | yes | yes | 18 | 42 s | validate: registry.terraform.io/hashicorp/aws: the cached package for registry.terraform.io/hashicorp/aws 6.75.0 (in .terraform/providers) does not match any of the checksums recorded in the dependency lock file |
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
