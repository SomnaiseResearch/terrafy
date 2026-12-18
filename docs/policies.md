# Policies

Terrafy ships a Rego policy pack that runs inside the binary through an embedded [Open Policy Agent](https://www.openpolicyagent.org/). It needs no installed tool, no network and no credentials, so it is always part of the quality gate, of `terrafy scan` and of `terrafy check`. The one exception is TFY-AWS-024, which reads the public AWS service reference (see [IAM action names](#iam-action-names)) and is skipped offline. Its findings are merged with those of Trivy, Checkov, KICS and TFLint when they are installed.

The pack follows the CIS Foundations Benchmarks for AWS, Azure and Google Cloud where a control can be checked from Terraform code, and adds a few high-confidence rules that no CIS control covers.

## Profiles

| Profile | What runs | Use it for |
|---|---|---|
| `baseline` (default) | Rules with a clear, almost always wanted fix: open SSH or RDP, unencrypted databases, public buckets and datasets, wildcard IAM, TLS minimums | Everyday work: the agent fixes high findings and mentions the rest |
| `cis` | Every rule, including the CIS controls that are a matter of policy (flow logs, key rotation, CloudTrail settings, password policy, network defaults) | Audits, regulated environments, landing zones |
| `off` | Nothing | When another policy system owns this job |

Set it in the configuration (`[policy] profile = "cis"`), per command (`terrafy scan --profile cis`, `terrafy policy --profile baseline`) or in a project file. An untrusted project may tighten the profile but cannot turn it off.

## How findings are used

Security work can crowd out the task: an agent that chases every scanner message changes behavior nobody asked to change. Terrafy ranks the work explicitly, in the gate and in its system prompt.

1. **Functional errors first.** Schema and `terraform validate` errors block before anything else.
2. **High and critical findings in changed files block, when the evidence is strong.** A high finding blocks when the built-in policy pack reports it or at least two scanners agree; critical findings always block. A high rating from a single scanner alone (for example customer managed keys on every bucket) is shown as a note to review. The agent fixes blocking findings before it finishes its turn. Findings the module already had when the turn began do not block, even in a file the turn edited: they are notes, so the agent does not change what it was not asked to (some fixes replace deployed objects). The threshold is `[gate] fail_on`.
3. **Medium and low findings are suggestions.** The agent mentions them and fixes them only when the fix is small and keeps the requested behavior.
4. **Explicit requirements win.** When a rule conflicts with what the user asked for (a website bucket that must be public, SSH from a known jump host), the agent keeps the requirement, adds a suppression with the reason and tells the user.
5. **Suppressions need a reason.** The gate rejects a new suppression comment without one, and shows every new suppression to the user.
6. **Regressions are visible.** The gate remembers its last check per module and marks findings that appeared after a fix.

## Suppressing a rule

Put `terrafy:ignore:<rule id>` and a reason in a comment inside the block or directly above it:

```hcl
# terrafy:ignore:TFY-AWS-007 static website bucket, public by design (ticket WEB-142)
resource "aws_s3_bucket" "site" {
  bucket = "www.example.com"
}
```

An exception can end: `until=2027-03-01` (or `expires=`) anywhere in the comment makes it hold through that day. After it, the finding counts again, and the gate and `scan` name the exception that ended, so a temporary decision cannot become a permanent one by being forgotten:

```hcl
# terrafy:ignore:TFY-AWS-005 legacy instance, encrypted copy in migration (OPS-311) until=2027-03-01
resource "aws_db_instance" "legacy" {
```

The suppression applies to that resource only. Any rule id of the finding works, also the id another scanner reported (`CKV2_AWS_6`, `AVD-AWS-0086`): Terrafy merges the reports of all scanners about the same problem, and one reasoned comment accepts all of them. The scanners' own syntax (`checkov:skip=`, `trivy:ignore:`, `kics-scan ignore-line`, `tflint-ignore:`) works too and is audited the same way.

## Scanner noise

Scanners' checks lag behind the providers. Terrafy leaves out findings the configuration meets in a way the scanner does not know, and says so in the report: a CloudFront distribution that logs through standard logging v2 (`aws_cloudwatch_log_delivery_source` with the distribution's ARN as `resource_arn`) is not "without logging", though checkov and Trivy look only at its `logging_config`.

## How the pack reads your code

The policies see a normalized model of the configuration, built without running Terraform:

- literal values, variable defaults, literal locals and pure functions such as `jsonencode`, `merge` or `format` are evaluated;
- references between resources are recorded, so a rule can ask whether a bucket has a public access block or a VPC a flow log, also through an `aws_iam_policy_document`;
- values that are only known after apply are **unknown**, and an unknown value never triggers a finding.

The same rules can run on a plan (`terraform show -json`), where more values are known. The pack does not follow resources in other configurations: an account setting managed in another stack is invisible to it, and rules that depend on such settings (account-wide S3 public access block, organization trails) only judge what the configuration declares.

## Rules

The rule IDs are stable. "Pinned version" is the CIS control the finding reports; "newest version" is the same control in the newest benchmark release that a source maps.

| Rule | Severity | Profile | Resources | Finding | CIS, pinned version | CIS, newest version |
|---|---|---|---|---|---|---|
| TFY-AWS-001 | high | baseline | `aws_security_group`<br>`aws_security_group_rule`<br>`aws_vpc_security_group_ingress_rule` | Security group allows SSH or RDP from the internet | AWS 5.0.0: 5.3, 5.4 | AWS 7.1.0: 6.3, 6.4 |
| TFY-AWS-002 | medium, low | cis | `aws_default_security_group`<br>`aws_vpc` | The default security group allows traffic<br>The VPC's default security group keeps the AWS default rules | AWS 5.0.0: 5.5 | AWS 7.1.0: 6.5 |
| TFY-AWS-003 | low | cis | `aws_vpc` | VPC has no flow log | AWS 5.0.0: 3.7 | AWS 7.1.0: 4.7 |
| TFY-AWS-004 | medium | baseline | `aws_ebs_volume` | EBS volume is not encrypted | none | none |
| TFY-AWS-005 | high | baseline | `aws_db_instance`<br>`aws_rds_cluster` | Database storage is not encrypted at rest | AWS 5.0.0: 2.2.1 | AWS 7.1.0: 3.2.1 |
| TFY-AWS-006 | high | baseline | `aws_db_instance`<br>`aws_rds_cluster_instance` | Database instance is publicly accessible | AWS 5.0.0: 2.2.3 | AWS 7.1.0: 3.2.3 |
| TFY-AWS-007 | medium | baseline | `aws_s3_bucket` | S3 bucket has no public access block | AWS 5.0.0: 2.1.4 | AWS 7.1.0: 3.1.4 |
| TFY-AWS-008 | high | baseline | `aws_s3_bucket_public_access_block` | S3 public access block disables &lt;setting&gt; | AWS 5.0.0: 2.1.4 | AWS 7.1.0: 3.1.4 |
| TFY-AWS-009 | low | cis | `aws_s3_bucket` | S3 bucket policy does not deny requests without TLS | AWS 5.0.0: 2.1.1 | AWS 7.1.0: 3.1.1 |
| TFY-AWS-011 | medium | cis | `aws_cloudtrail` | CloudTrail trail is not multi-region | AWS 5.0.0: 3.1 | AWS 7.1.0: 4.1 |
| TFY-AWS-012 | medium | cis | `aws_cloudtrail` | CloudTrail log file validation is disabled | AWS 5.0.0: 3.2 | AWS 7.1.0: 4.2 |
| TFY-AWS-013 | low | cis | `aws_cloudtrail` | CloudTrail logs are not encrypted with KMS | AWS 5.0.0: 3.5 | AWS 7.1.0: 4.5 |
| TFY-AWS-014 | medium | cis | `aws_kms_key` | KMS key rotation is disabled | AWS 5.0.0: 3.6 | AWS 7.1.0: 4.6 |
| TFY-AWS-015 | medium | cis | `aws_iam_account_password_policy` | IAM password policy allows passwords shorter than 14 characters | AWS 5.0.0: 1.7 | AWS 7.1.0: 2.8 |
| TFY-AWS-016 | low | cis | `aws_iam_account_password_policy` | IAM password policy allows password reuse | AWS 5.0.0: 1.8 | AWS 7.1.0: 2.9 |
| TFY-AWS-017 | high | baseline | `aws_iam_group_policy`<br>`aws_iam_policy`<br>`aws_iam_role_policy`<br>`aws_iam_user_policy`<br>data `aws_iam_policy_document` | IAM policy grants full administrative privileges (Action * on Resource *) | AWS 5.0.0: 1.15 | AWS 7.1.0: 2.14 |
| TFY-AWS-018 | medium | cis | `aws_instance`<br>`aws_launch_template` | Instance metadata service v1 is allowed | AWS 5.0.0: 5.7 | AWS 7.1.0: 6.7 |
| TFY-AWS-019 | medium | cis | `aws_efs_file_system` | EFS file system is not encrypted at rest | AWS 5.0.0: 2.3.1 | AWS 7.1.0: 3.3.1 |
| TFY-AWS-020 | medium | cis | `aws_ebs_encryption_by_default` | EBS encryption by default is turned off | AWS 5.0.0: 5.1.1 | AWS 7.1.0: 6.1.1 |
| TFY-AWS-021 | high | baseline | `aws_s3_bucket_acl`<br>`aws_s3_bucket` | S3 ACL on a bucket that does not accept ACLs (a correctness rule: S3 rejects the apply) | none | none |
| TFY-AWS-022 | critical | baseline | `aws_iam_role` | IAM role can be assumed by any AWS account (Principal * without a condition) | none | none |
| TFY-AWS-023 | high | baseline | `aws_s3_bucket_policy`<br>`aws_sqs_queue_policy`<br>`aws_sns_topic_policy`<br>`aws_kms_key`<br>`aws_ecr_repository_policy`<br>`aws_secretsmanager_secret_policy` | Resource policy lets anyone access it (Principal * without a condition) | none | none |
| TFY-AWS-024 | high | baseline | `aws_iam_policy_document`<br>`policy` and `*_policy` arguments of AWS resources | IAM action does not exist (a correctness rule: it grants nothing, and the workload fails with AccessDenied) | none | none |
| TFY-AWS-025 | high or medium | baseline | `aws_iam_policy_attachment` | The attachment is exclusive: it detaches the policy from every other user, role and group (high for AWS managed policies, which are usually attached elsewhere) | none | none |
| TFY-AWS-026 | medium | baseline | `aws_ecs_task_definition` (each image in `container_definitions`)<br>`aws_lambda_function` (`image_uri`) | Container image has no fixed version: no tag, `latest`, and no digest, so two deployments of the same code can run different images and a rollback does not return to the old one | none | none |
| TFY-AWS-027 | medium | baseline | `aws_db_instance`, `aws_rds_cluster`, `aws_docdb_cluster` (`deletion_protection`)<br>`aws_dynamodb_table` (`deletion_protection_enabled`) | Database or table has no deletion protection: one destroy, a wrong state file or a renamed resource deletes the data | none | none |
| TFY-AWS-029 | medium | baseline | `aws_s3_bucket_policy`, `aws_sqs_queue_policy`, `aws_sns_topic_policy`, `aws_kms_key`, `aws_sqs_queue`, `aws_sns_topic`, `aws_secretsmanager_secret_policy`, `aws_ecr_repository_policy` (`policy`) | Resource policy lets an AWS service in without saying whose resource may use it (confused deputy): no `aws:SourceArn`, `aws:SourceAccount` or organization condition (KMS encryption context and `kms:ViaService` count for key policies) | none | none |
| TFY-AWS-030 | medium | baseline | `aws_lambda_permission` | Lambda permission for a service principal without `source_arn` or `source_account`: the service may invoke the function for any account's resource | none | none |
| TFY-AWS-028 | medium | baseline | `aws_db_instance`, `aws_rds_cluster` | Destroying the database leaves nothing to restore from: no deletion protection and `skip_final_snapshot = true` (its automated backups go too, as `delete_automated_backups` defaults to true) | none | none |
| TFY-GEN-001 | high | baseline | any resource | Secret in code: a password, token, key or secret argument has a literal value (also through a variable default) | none | none |
| TFY-GEN-002 | critical | baseline | `provider` blocks | Credentials in code: a provider sets access keys, secrets or tokens | none | none |
| TFY-GEN-003 | high | baseline | any resource (`user_data`, `user_data_base64`, `custom_data`, `metadata_startup_script`, startup scripts in `metadata`) | Secret in code: a boot script assigns a literal password, token or key (`DB_PASSWORD=...`, `password: ...`, `--password ...`); the title names the variable, never the value. Values the script reads at boot (`$(aws secretsmanager ...)`), placeholders (`<PASSWORD>`, `{{ ... }}`) and Terraform references (`${var.x}`) do not count | none | none |
| TFY-AZ-001 | high | baseline | `azurerm_storage_account` | Storage account accepts unencrypted HTTP | Azure 2.0.0: 3.1 | Azure 6.0.0: 9.3.4 |
| TFY-AZ-002 | high | baseline | `azurerm_storage_account` | Storage account allows TLS versions below 1.2 | Azure 2.0.0: 3.15 | Azure 6.0.0: 9.3.6 |
| TFY-AZ-003 | high | baseline | `azurerm_storage_account` | Storage account allows public blob access | Azure 2.0.0: 3.7 | Azure 6.0.0: 9.3.8 |
| TFY-AZ-004 | low | cis | `azurerm_storage_account` | Storage account network access is not denied by default | Azure 2.0.0: 3.8 | Azure 6.0.0: 9.3.2.2, 9.3.2.3 |
| TFY-AZ-005 | medium | cis | `azurerm_key_vault` | Key Vault purge protection is disabled | Azure 2.0.0: 8.5 | Azure 6.0.0: 8.3.5 |
| TFY-AZ-006 | high | baseline | `azurerm_network_security_group`<br>`azurerm_network_security_rule` | Network security rule allows SSH or RDP from the internet<br>Network security group allows SSH or RDP from the internet | Azure 2.0.0: 6.1, 6.2 | Azure 6.0.0: 7.1, 7.2 |
| TFY-AZ-007 | medium | cis | `azurerm_mssql_server` | SQL server is reachable from public networks | Azure 2.0.0: 4.1.2 | none |
| TFY-AZ-008 | high | baseline | `azurerm_mssql_server` | SQL server allows TLS versions below 1.2 | none | none |
| TFY-AZ-009 | high | baseline | `azurerm_linux_function_app`<br>`azurerm_linux_web_app`<br>`azurerm_windows_function_app`<br>`azurerm_windows_web_app` | App Service accepts HTTP | Azure 2.0.0: 9.2 | none |
| TFY-AZ-010 | medium | cis | `azurerm_linux_web_app`<br>`azurerm_windows_web_app` | App Service allows TLS versions below 1.2 | Azure 2.0.0: 9.3 | none |
| TFY-AZ-011 | high | baseline | `azurerm_postgresql_flexible_server_configuration` | PostgreSQL server allows connections without TLS | Azure 3.0.0: 5.2.1 | none |
| TFY-AZ-012 | high | baseline | `azurerm_mssql_firewall_rule` | SQL firewall rule admits every internet address | Azure 2.0.0: 4.1.2 | none |
| TFY-GCP-001 | medium | baseline | `google_storage_bucket` | Bucket does not use uniform bucket-level access | GCP 3.0: 5.2 | GCP 5.0.1: 5.2 |
| TFY-GCP-002 | low | cis | `google_storage_bucket` | Bucket does not enforce public access prevention | GCP 3.0: 5.1 (prevention) | GCP 5.0.1: 5.1 (prevention) |
| TFY-GCP-003 | high | baseline | `google_storage_bucket_iam_binding`<br>`google_storage_bucket_iam_member` | Bucket is granted to allUsers or allAuthenticatedUsers | GCP 3.0: 5.1 | GCP 5.0.1: 5.1 |
| TFY-GCP-004 | high | baseline | `google_compute_firewall` | Firewall allows SSH or RDP from the internet | GCP 3.0: 3.6, 3.7 | GCP 5.0.1: 3.6, 3.7 |
| TFY-GCP-005 | high | baseline | `google_sql_database_instance` | Cloud SQL accepts connections from any address | GCP 3.0: 6.5 | GCP 5.0.1: 6.5 |
| TFY-GCP-006 | medium | cis | `google_sql_database_instance` | Cloud SQL does not require SSL | GCP 3.0: 6.4 | GCP 5.0.1: 6.4 |
| TFY-GCP-007 | medium | cis | `google_compute_instance` | Instance uses the default service account with full API access | GCP 3.0: 4.2 | GCP 5.0.1: 4.2 |
| TFY-GCP-008 | medium | cis | `google_compute_instance` | OS Login is disabled on the instance | GCP 3.0: 4.4 | GCP 5.0.1: 4.4 |
| TFY-GCP-009 | medium | cis | `google_compute_instance`<br>`google_compute_instance_template`<br>`google_compute_region_instance_template` | Shielded VM protection &lt;setting&gt; is turned off | GCP 3.0: 4.8 | GCP 5.0.1: 4.8 |
| TFY-GCP-010 | medium | cis | `google_kms_crypto_key` | KMS key is not rotated at least every 90 days | GCP 3.0: 1.10 | GCP 5.0.1: 1.11 |
| TFY-GCP-011 | low | cis | `google_compute_subnetwork` | Subnet has no VPC flow logs<br>Subnet flow logs do not capture everything the benchmark asks for | GCP 3.0: 3.8 | GCP 5.0.1: 3.10 |
| TFY-GCP-012 | high | baseline | `google_bigquery_dataset`<br>`google_bigquery_dataset_iam_binding`<br>`google_bigquery_dataset_iam_member` | BigQuery dataset is granted to allUsers or allAuthenticatedUsers | GCP 3.0: 7.1 | GCP 5.0.1: 7.1 |
| TFY-GCP-013 | low | cis | `google_sql_database_instance` | Cloud SQL instance has a public IP address | GCP 3.0: 6.6 | GCP 5.0.1: 6.7 |
| TFY-GCP-014 | critical | baseline | `google_project_iam_member`<br>`google_project_iam_binding`<br>`google_folder_iam_*`<br>`google_organization_iam_*`<br>`google_project_iam_policy` | Project, folder or organization role granted to allUsers or allAuthenticatedUsers | none | none |
| TFY-GCP-015 | high | baseline | `google_project_iam_policy`<br>`google_folder_iam_policy`<br>`google_organization_iam_policy` | IAM policy resource replaces every grant on the project, folder or organization, including Google's service agents | none | none |
| TFY-GCP-016 | medium | baseline | `google_project_iam_binding`<br>`google_folder_iam_binding`<br>`google_organization_iam_binding` | IAM binding removes every other member of its role | none | none |

Sources and versions:

- **Pinned versions.** Each provider is pinned to the newest benchmark version whose numbering two independent sources confirm: CIS AWS Foundations **5.0.0** ([AWS Security Hub](https://docs.aws.amazon.com/securityhub/latest/userguide/cis-aws-foundations-benchmark.html) and the [Prowler](https://github.com/prowler-cloud/prowler/tree/8f909f47bef117e1aad28fea67bb35472aff733e/prowler/compliance) compliance mapping), CIS Microsoft Azure Foundations **2.0.0** ([Microsoft Learn](https://learn.microsoft.com/en-us/azure/governance/policy/samples/cis-azure-2-0-0) and Prowler) and CIS Google Cloud Platform Foundation **3.0** ([Security Command Center](https://cloud.google.com/security-command-center/docs/concepts-vulnerabilities-findings) and Prowler).
- **Single source.** TFY-AWS-017 (AWS 5.0.0 1.15; Security Hub maps no 5.0.0 control to it) and TFY-AZ-011 (Azure 3.0.0 5.2.1, flexible servers) rest on the Prowler mapping alone. So do all IDs in the "newest version" column: AWS 7.1.0, Azure 6.0.0 and GCP 5.0.1.
- **No newer Azure ID.** From Azure Foundations 4.0.0 on, SQL, App Service and PostgreSQL controls moved to separate CIS benchmarks (Azure Database Services, Azure Compute Services) that no source we checked maps. Azure Foundations 7.0.0 is not mapped by any source yet.
- **Not CIS.** TFY-AWS-004 and TFY-AZ-008 are good practice without a verified CIS control. S3 versioning is not a CIS control and is left to the external scanners.
- CIS benchmark texts are published by the Center for Internet Security. Terrafy does not include them; the titles above are our own words.

Mappings were checked on 2026-12-14. Benchmark numbering changes between versions (AWS shifted every section by one from 5.0.0 to 6.0.0, Azure renumbered in 4.0.0 and 5.0.0), so the IDs always name their version.

## Writing your own rules

Custom rules use the same contract as the built-in pack. Put `.rego` files in `~/.terrafy/policies` or, for a trusted project, in a directory listed in `[policy] dirs`:

```toml
[policy]
profile = "baseline"
dirs = [".terrafy/policies"]
```

A rule is a package below `terrafy.rules` with a `findings` set. The helpers in [`internal/policy/rules/lib.rego`](../internal/policy/rules/lib.rego) are available as `data.terrafy.lib`:

```rego
package terrafy.rules.acme

import data.terrafy.lib
import rego.v1

# Every S3 bucket needs a cost center tag.
findings contains f if {
	some r in lib.resources("aws_s3_bucket")
	not lib.unknown(r, "tags")
	tags := lib.val(r, "tags", {})
	not tags.CostCenter
	f := object.union(
		lib.finding("ACME-001", r, "medium", "baseline", "Bucket has no CostCenter tag", "Add tags = { CostCenter = ... }."),
		{"reference": "ACME tagging standard 2.1"},
	)
}
```

| Helper | Meaning |
|---|---|
| `lib.resources(type)`, `lib.datas(type)` | Managed resources or data sources of a type |
| `lib.val(r, key, default)` | A known attribute value, or `default` when it is not set |
| `lib.unknown(r, key)` | The value is only known after apply |
| `lib.known_false(r, key)` | The attribute is explicitly `false` |
| `lib.first(obj, key)` | The first nested block, or `{}` |
| `lib.referenced(addr, type, attr)` | A resource of `type` references `addr` in `attr` |
| `lib.public_cidr(c)`, `lib.public_source(s)` | `0.0.0.0/0`, `::/0`, and Azure's `*`, `Internet`, `Any` |
| `lib.finding(id, r, severity, profile, title, fix)` | Builds a finding with file and line |

Custom policies run sandboxed: `http.send`, `net.lookup_ip_addr` and `opa.runtime` are not available, so a policy file cannot send data anywhere. Try rules with `terrafy policy --json`, or let the agent prove them with `tf_policy_test`: it compiles the directory, runs it on fixture modules and compares the rule ids each one reports with the ids it expects, and says whether the gate runs the directory yet.

## IAM action names

An IAM action that AWS does not know grants nothing. The policy passes review and `terraform apply`, and the workload fails with AccessDenied at run time. Models write such actions often, usually by naming the API operation instead of the action that authorizes it: `DeleteBucketOwnershipControls` is authorized by `s3:PutBucketOwnershipControls`, and `s3:DeleteBucketOwnershipControls` does not exist.

TFY-AWS-024 checks every action in `aws_iam_policy_document` statements and in JSON policies (`Action` and `NotAction`, also inside a `jsonencode()` that refers to other resources) against the [AWS service authorization reference](https://servicereference.us-east-1.amazonaws.com/), which AWS publishes for programmatic use. Wildcards must match at least one action. The finding names the right action when the wrong one is an API operation, and the closest names for a typo.

- The reference is fetched per service (only the services your policies use) and cached for a day under `~/.terrafy/cache/iam-reference`. An action or service the copy does not know is looked up again once the copy is older than ten minutes, so something AWS launched today is not reported as wrong.
- Answers that do not look like the reference (a proxy or captive portal) are neither used nor cached.
- Offline, an older copy is used and its findings are rated medium with a note; without any copy the rule reports nothing: an action that cannot be verified is not reported as wrong.
- `*:*` and other wildcards in the service prefix are not checked.
- `[policy] iam_actions = "off"` turns the check off. An untrusted project cannot turn it off.
- Suppress one resource with `# terrafy:ignore:TFY-AWS-024 <reason>`, for example for an action AWS has announced but not yet published.

