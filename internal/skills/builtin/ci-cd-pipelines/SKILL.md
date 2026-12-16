---
name: ci-cd-pipelines
description: "Build CI/CD for Terraform (GitHub Actions or GitLab CI) with fmt, validate, lint, security scans and plans on pull requests, OIDC instead of static cloud keys, and gated applies."
---
# Terraform in CI/CD

## Pull requests
1. `terraform fmt -check -recursive`
2. `terraform init -backend=false` and `terraform validate` per root module
3. `tflint --recursive` and a security scanner (trivy config, checkov)
4. `terraform plan -out=tfplan` per changed root module with read-only cloud credentials; post the plan summary as a PR comment (`terrafy -p` with JSON output can summarize it)

## Apply
- Only from the main branch after review, per environment, with a manual approval gate (GitHub environments with required reviewers).
- Apply exactly the reviewed plan file (`terraform apply tfplan`) or re-plan and require no unexpected changes.
- Serialize runs per state (concurrency groups) so two pipelines never apply the same state.

## Credentials with OIDC, no static keys
- AWS: `aws-actions/configure-aws-credentials` with `role-to-assume`; restrict the role trust policy to the repository and branch or environment (`token.actions.githubusercontent.com:sub`).
- Azure: `azure/login` with a federated credential on an app registration or managed identity.
- Google Cloud: `google-github-actions/auth` with a Workload Identity Provider.
- Set `permissions: id-token: write, contents: read` in the workflow.
- The role the pipeline assumes should allow what the module needs, not `AdministratorAccess`. For AWS modules run `sandbox_apply` with `iam: true`: it records the provider's requests while the module is applied, planned again and destroyed in the sandbox, and returns a read-only plan role, an apply role and a destroy role. Use the plan role for pull requests and the apply role for the protected branch, scope `Resource` to the module's ARNs, and say that a real account can need more (KMS, `iam:PassRole`).

## GitHub Actions skeleton
```yaml
name: terraform
on: [pull_request]
permissions:
  id-token: write
  contents: read
  pull-requests: write
jobs:
  plan:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: hashicorp/setup-terraform@v3
      - run: terraform fmt -check -recursive
      - run: terraform init -input=false
      - run: terraform validate
      - run: terraform plan -input=false -out=tfplan
```
Pin action versions (ideally to commit SHAs) and keep plan artifacts private, since plans can contain sensitive values.
