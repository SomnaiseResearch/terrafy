---
name: aws-iam-least-privilege
description: "Write AWS IAM roles and policies with least privilege using aws_iam_policy_document, conditions and scoped resources instead of wildcards."
---
# Least privilege IAM on AWS

- Build policies with the `aws_iam_policy_document` data source, not inline JSON strings: it validates structure and composes with `source_policy_documents`.
- No `"*"` actions with `"*"` resources. Name the exact actions (`s3:GetObject`) and scope resources to ARNs. Some actions only accept `"*"` as resource (for example many `List*` and `Describe*` calls); keep those in a separate statement.
- Look actions up with `aws_iam_actions` instead of guessing: it lists a service's actions with access level and resource types (an action without resource types only accepts `"*"`), and maps API operations to the actions that authorize them. Many operations need a differently named action: `DeleteBucketOwnershipControls` needs `s3:PutBucketOwnershipControls`, `GetBucketNotificationConfiguration` needs `s3:GetBucketNotification`. The quality gate rejects actions that do not exist (TFY-AWS-024).
- Use conditions: `aws:SourceAccount` and `aws:SourceArn` for service principals (confused deputy protection), `aws:PrincipalOrgID`, `aws:SecureTransport`, `kms:ViaService`.
- Trust policies: restrict `assume_role_policy` principals; for GitHub OIDC restrict `token.actions.githubusercontent.com:sub` to the repository and branch or environment.
- Prefer one role per workload; attach policies with `aws_iam_role_policy_attachment` or `aws_iam_role_policy` (inline, lifecycle bound to the role).
- Avoid `aws_iam_policy_attachment` (it is exclusive and detaches the policy from everything else).
- Permission boundaries limit what delegated role creation can grant.
- Validate with IAM Access Analyzer policy validation where available, and run `scan`.
