---
name: aws-foundations
description: "Structure AWS Terraform projects: provider setup with default tags and role assumption, multi-account and multi-region layouts, naming, and when to use community modules."
---
# AWS foundations

## Provider
```hcl
provider "aws" {
  region = var.region

  default_tags {
    tags = {
      Project     = var.project
      Environment = var.environment
      ManagedBy   = "terraform"
    }
  }
}
```
- Cross-account: `assume_role { role_arn = ... }` in the provider block; aliases (`provider "aws" { alias = "us_east_1" }`) for second regions, passed to modules with `providers = { aws = aws.us_east_1 }`.
- Never put access keys in code; rely on the default credential chain, SSO profiles or OIDC in CI.
- `allowed_account_ids` protects against applying to the wrong account.

## Layout
- One root module per environment and component (`envs/prod/network`, `envs/prod/app`), small blast radius per state.
- Shared logic in `modules/`; environments differ only in variables.
- Look up AMIs with `aws_ami` data sources (filter by owner and name), availability zones with `aws_availability_zones`.

## Community modules
terraform-aws-modules (vpc, eks, rds, s3-bucket, iam, ...) are widely used: find them with `tf_registry`, read inputs with `tf_registry` module=..., and pin exact versions. Prefer them over hand-written VPCs or EKS clusters unless the project has its own modules.

## Checklist
- Encryption at rest everywhere (EBS default encryption, RDS storage_encrypted, S3 SSE, KMS for sensitive data).
- No public IPs or 0.0.0.0/0 ingress except on load balancers that must be public.
- CloudTrail, Config and VPC flow logs usually live in a separate security account; check what the organization already has before adding them.
