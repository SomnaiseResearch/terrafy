# Security review in three passes

## Before writing

Run `terra controls aws_db_instance` to list the identifiers and criteria relevant to RDS. The same lookup is available to the model. In this example the checks cover encryption, upgrades, exposure, availability, credentials and recovery. The lookup is guidance until Terra sees a plan.

## Before saving

`terra check` reports local HCL findings with file, line, resource and remediation. It recognizes selected literal credentials, wildcard IAM statements, public ingress, public data stores and public IAM grants. Dynamic expressions, indirect statements and external templates need additional review.

`terra review all` runs up to two scanners at once in independent temporary copies. Terraform configuration, test files and the lock file are in scope. Terrascan receives configuration without test definitions. The Gitleaks integration covers the snapshot, not Git history. Checkov uploads and external module downloads are disabled by its arguments. Terrascan can contact a provider registry and may reject current Terraform syntax. TFLint and Trivy run with their own rule sets. Trivy and tfsec overlap. Never add finding counts across scanners as if they were distinct vulnerabilities.

| Status | Meaning |
| --- | --- |
| pass | Scanner completed and returned no findings |
| findings | Scanner returned at least one finding. Severity is UNRATED where the source omitted it |
| skipped | Scanner reported no applicable checks or resources |
| missing | Executable missing on PATH |
| error | Tool, parser, timeout or report failed. Coverage is incomplete |

Conftest runs the embedded Rego rules in `internal/scan/policy`. A trusted `TERRA_POLICY_DIR` can add policies in the main namespace. The distribution includes OPA through both the Go evaluation library and Conftest. Policy code is executable and must be reviewed.

## Before deployment

`terraform show -json my.plan | terra policy` evaluates proposed managed resources in memory. Terraform plan files and JSON may contain sensitive data. The agent's plan policy tool requires explicit approval for a project-relative JSON file and receives only verdicts and criteria.

The research package provides **51 checks mapped to CIS AWS Foundations v7.0.0 and 29 additional hardening controls**. Their 257 criteria run using the embedded OPA library. Terra selects rules by the post-change resource types, ignores deletions and data sources, and evaluates universal AWS checks when AWS resources are present. A research task can require resources absent from a real partial plan. These two notions of applicability differ. A plan does not establish account-level compliance.

The 331 regression fixtures require matching verdicts, matching supplied scores and inclusion of the expected failing criteria. Extra violations are allowed by the original suite. The tests require both a passing and a failing example for every AWS control. See the [attribution and scope](../internal/policy/aws/NOTICE.md).

Terra contributes twelve independent plan checks. They are hardening rules and carry no claim of CIS certification.

| Cloud | Resource | Checks |
| --- | --- | --- |
| Azure | Storage account and container | HTTPS, minimum TLS version, anonymous access settings and private container ACL |
| Azure | Key Vault and SQL Server | Purge protection and public network access |
| Google Cloud | Storage bucket | Public access prevention, uniform access and versioning |
| Google Cloud | Cloud SQL and GKE | Public IPv4, backups and private cluster nodes |

A passing AWS result with unknown values on a triggering resource is marked for review. A failed check can also depend on an unresolved attribute. Azure and Google Cloud checks report missing or unknown inputs for review. Scores are per control. Review flags and absent coverage deserve manual inspection even if the command exits successfully.
