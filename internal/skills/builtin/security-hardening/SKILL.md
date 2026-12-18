---
name: security-hardening
description: "Fix security scanner findings in Terraform properly, handle secrets with sensitive, ephemeral and write-only values, and avoid fixes that only silence the scanner."
---
# Security hardening

## Fix, do not silence
Studies of automated IaC repair found that many fixes which make the targeted check pass leave the vulnerability in place or break another check. So:
1. Understand the finding: what attacker capability does it prevent?
2. Change the configuration so the risk is gone (encryption on, access closed, privilege narrowed).
3. Run `scan` again on the whole module, not just the one check.
4. A suppression (`#checkov:skip=CKV_AWS_18:reason`, `#trivy:ignore:AVD-AWS-0089`, `#tfsec:ignore:...`, `# tflint-ignore: rule`, `# kics-scan ignore-line`) is acceptable only for a real false positive or an accepted risk the user confirmed, and always with the reason. The quality gate blocks suppressions without a reason.

## Common fixes
- Public exposure: close 0.0.0.0/0 ingress, enable public access blocks, use private endpoints.
- Encryption: enable at rest (KMS or provider default) and in transit (TLS minimums, HTTPS only).
- Logging: access logs, audit logs, flow logs (consider cost and where logs go).
- IAM: remove wildcards, scope resources, add conditions (see aws-iam-least-privilege).
- Deletion protection and backups on stateful resources.

## Secrets
- Never literals in .tf or .tfvars. Use variables with `sensitive = true` and pass values from the environment (`TF_VAR_...`), or read them with an ephemeral secret manager resource (`ephemeral "aws_secretsmanager_secret_version"`). A secret manager data source writes the secret into state; the gate notes where the provider offers an ephemeral resource or a write-only argument instead.
- Ephemeral resources and values (Terraform 1.10+) keep secrets out of state and plan files; write-only arguments (Terraform 1.11+, for example password arguments ending in `_wo` on some AWS resources) send a value without storing it. Check support with `tf_schema` (write-only attributes are marked W).
- Generated passwords from `random_password` land in state: protect the state, or let the cloud manage the secret (for example managed master passwords on RDS).
- `tf_state` with op=secrets lists the sensitive values an existing state holds (paths only, never values) with the write-only argument or ephemeral resource that keeps each out. Use it when asked about secrets, after an exposure (those are what to rotate), and before moving a secret to a write-only argument.
- TFY-GEN-001 and TFY-GEN-002 flag secrets and provider credentials written into code, also through variable defaults; TFY-GEN-003 flags passwords, tokens and keys a boot script assigns (`user_data`, `custom_data`, startup scripts), which the script should fetch at boot with the instance's role or identity instead. They cannot be suppressed: when the user dictates a password, build what they asked for without the literal (a managed or generated secret, or a sensitive variable without a default) and tell them why and where the secret lives now.

## Scanner disagreement
Scanners overlap only partly and sometimes check outdated argument names. When tools disagree, read the actual configuration and decide; say which tool reported what.
