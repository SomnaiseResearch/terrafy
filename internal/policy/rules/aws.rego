package terrafy.rules.aws

import data.terrafy.lib
import rego.v1

all_protocol(p) if lower(sprintf("%v", [p])) in {"-1", "all"}

tcp(p) if lower(sprintf("%v", [p])) in {"tcp", "6", "-1", "all"}

admin_open(cidrs, protocol, from, to) if {
	some c in cidrs
	lib.public_cidr(c)
	tcp(protocol)
	lib.covers_admin(from, to)
}

admin_open(cidrs, protocol, from, to) if {
	some c in cidrs
	lib.public_cidr(c)
	all_protocol(protocol)
}

title_admin := "Security group allows SSH or RDP from the internet"

fix_admin := "Restrict the source to known CIDRs or security groups; reach instances through SSM Session Manager instead of open SSH or RDP."

findings contains f if {
	some r in lib.resources("aws_security_group")
	some rule in object.get(r.values, "ingress", [])
	cidrs := array.concat(object.get(rule, "cidr_blocks", []), object.get(rule, "ipv6_cidr_blocks", []))
	admin_open(cidrs, object.get(rule, "protocol", ""), object.get(rule, "from_port", -1), object.get(rule, "to_port", -1))
	f := lib.finding("TFY-AWS-001", r, "high", "baseline", title_admin, fix_admin)
}

findings contains f if {
	some r in lib.resources("aws_security_group_rule")
	lib.val(r, "type", "") == "ingress"
	cidrs := array.concat(lib.val(r, "cidr_blocks", []), lib.val(r, "ipv6_cidr_blocks", []))
	admin_open(cidrs, lib.val(r, "protocol", ""), lib.val(r, "from_port", -1), lib.val(r, "to_port", -1))
	f := lib.finding("TFY-AWS-001", r, "high", "baseline", title_admin, fix_admin)
}

findings contains f if {
	some r in lib.resources("aws_vpc_security_group_ingress_rule")
	cidrs := [c | some c in [lib.val(r, "cidr_ipv4", ""), lib.val(r, "cidr_ipv6", "")]; c != ""]
	admin_open(cidrs, lib.val(r, "ip_protocol", ""), lib.val(r, "from_port", 0), lib.val(r, "to_port", 0))
	f := lib.finding("TFY-AWS-001", r, "high", "baseline", title_admin, fix_admin)
}

findings contains f if {
	some r in lib.resources("aws_default_security_group")
	count(object.get(r.values, "ingress", [])) + count(object.get(r.values, "egress", [])) > 0
	f := lib.finding("TFY-AWS-002", r, "medium", "cis", "The default security group allows traffic", "Leave the default security group without rules and use dedicated security groups.")
}

findings contains f if {
	some r in lib.resources("aws_vpc")
	not lib.referenced(r.address, "aws_default_security_group", "vpc_id")
	f := lib.finding("TFY-AWS-002", r, "low", "cis", "The VPC's default security group keeps the AWS default rules", "Add aws_default_security_group with vpc_id set to this VPC and no ingress or egress blocks; Terraform then removes all its rules.")
}

findings contains f if {
	some r in lib.resources("aws_vpc")
	not lib.referenced(r.address, "aws_flow_log", "vpc_id")
	f := lib.finding("TFY-AWS-003", r, "low", "cis", "VPC has no flow log", "Add an aws_flow_log for the VPC (to CloudWatch Logs or S3) for network forensics.")
}

findings contains f if {
	some r in lib.resources("aws_ebs_encryption_by_default")
	lib.known_false(r, "enabled")
	f := lib.finding("TFY-AWS-020", r, "medium", "cis", "EBS encryption by default is turned off", "Set enabled = true (one aws_ebs_encryption_by_default per region).")
}

findings contains f if {
	some r in lib.resources("aws_ebs_volume")
	not lib.unknown(r, "encrypted")
	lib.val(r, "encrypted", false) == false
	f := lib.finding("TFY-AWS-004", r, "medium", "baseline", "EBS volume is not encrypted", "Set encrypted = true (and kms_key_id for a customer managed key), or enable aws_ebs_encryption_by_default for the account.")
}

findings contains f if {
	some t in ["aws_db_instance", "aws_rds_cluster"]
	some r in lib.resources(t)
	not lib.unknown(r, "storage_encrypted")
	not "replicate_source_db" in object.keys(r.values)
	not lib.unknown(r, "replicate_source_db")
	lib.val(r, "storage_encrypted", false) == false
	f := lib.finding("TFY-AWS-005", r, "high", "baseline", "Database storage is not encrypted at rest", "Set storage_encrypted = true (encryption cannot be added to an existing instance without a snapshot restore).")
}

findings contains f if {
	some t in ["aws_db_instance", "aws_rds_cluster_instance"]
	some r in lib.resources(t)
	lib.val(r, "publicly_accessible", false) == true
	f := lib.finding("TFY-AWS-006", r, "high", "baseline", "Database instance is publicly accessible", "Set publicly_accessible = false and reach the database from private subnets.")
}

findings contains f if {
	some r in lib.resources("aws_s3_bucket")
	not lib.referenced(r.address, "aws_s3_bucket_public_access_block", "bucket")
	f := lib.finding("TFY-AWS-007", r, "medium", "baseline", "S3 bucket has no public access block", "Add aws_s3_bucket_public_access_block with all four settings true (account-level blocks also help).")
}

findings contains f if {
	some r in lib.resources("aws_s3_bucket_public_access_block")
	some k in ["block_public_acls", "block_public_policy", "ignore_public_acls", "restrict_public_buckets"]
	lib.known_false(r, k)
	f := lib.finding("TFY-AWS-008", r, "high", "baseline", sprintf("S3 public access block disables %s", [k]), "Set all four public access block settings to true unless the bucket must be public, and then document why.")
}

bucket_policies(addr) := [p | some p in lib.resources("aws_s3_bucket_policy"); addr in object.get(p.refs, "bucket", [])]

# tls_enforced holds when a policy of the bucket mentions aws:SecureTransport,
# directly or through an aws_iam_policy_document, or cannot be read statically.
tls_enforced(addr) if {
	some p in bucket_policies(addr)
	contains(lib.val(p, "policy", ""), "aws:SecureTransport")
}

tls_enforced(addr) if {
	some p in bucket_policies(addr)
	some doc in object.get(p.refs, "policy", [])
	some d in lib.datas("aws_iam_policy_document")
	d.address == doc
	some st in object.get(d.values, "statement", [])
	some c in object.get(st, "condition", [])
	object.get(c, "variable", "") == "aws:SecureTransport"
}

tls_enforced(addr) if {
	some p in bucket_policies(addr)
	lib.unknown(p, "policy")
	not policy_from_document(p)
}

policy_from_document(p) if {
	some doc in object.get(p.refs, "policy", [])
	startswith(doc, "data.aws_iam_policy_document.")
}

findings contains f if {
	some r in lib.resources("aws_s3_bucket")
	not tls_enforced(r.address)
	f := lib.finding("TFY-AWS-009", r, "low", "cis", "S3 bucket policy does not deny requests without TLS", "Add an aws_s3_bucket_policy with a Deny statement for all principals when aws:SecureTransport is false.")
}

findings contains f if {
	some r in lib.resources("aws_cloudtrail")
	lib.val(r, "is_multi_region_trail", false) == false
	not lib.unknown(r, "is_multi_region_trail")
	f := lib.finding("TFY-AWS-011", r, "medium", "cis", "CloudTrail trail is not multi-region", "Set is_multi_region_trail = true.")
}

findings contains f if {
	some r in lib.resources("aws_cloudtrail")
	lib.val(r, "enable_log_file_validation", false) == false
	not lib.unknown(r, "enable_log_file_validation")
	f := lib.finding("TFY-AWS-012", r, "medium", "cis", "CloudTrail log file validation is disabled", "Set enable_log_file_validation = true.")
}

findings contains f if {
	some r in lib.resources("aws_cloudtrail")
	not lib.unknown(r, "kms_key_id")
	lib.val(r, "kms_key_id", "") == ""
	f := lib.finding("TFY-AWS-013", r, "low", "cis", "CloudTrail logs are not encrypted with KMS", "Set kms_key_id to a customer managed KMS key.")
}

findings contains f if {
	some r in lib.resources("aws_kms_key")
	lib.val(r, "customer_master_key_spec", "SYMMETRIC_DEFAULT") == "SYMMETRIC_DEFAULT"
	not lib.unknown(r, "enable_key_rotation")
	lib.val(r, "enable_key_rotation", false) == false
	f := lib.finding("TFY-AWS-014", r, "medium", "cis", "KMS key rotation is disabled", "Set enable_key_rotation = true.")
}

findings contains f if {
	some r in lib.resources("aws_iam_account_password_policy")
	lib.val(r, "minimum_password_length", 6) < 14
	f := lib.finding("TFY-AWS-015", r, "medium", "cis", "IAM password policy allows passwords shorter than 14 characters", "Set minimum_password_length = 14 or more.")
}

findings contains f if {
	some r in lib.resources("aws_iam_account_password_policy")
	lib.val(r, "password_reuse_prevention", 0) < 24
	f := lib.finding("TFY-AWS-016", r, "low", "cis", "IAM password policy allows password reuse", "Set password_reuse_prevention = 24.")
}

wildcard(x) if x == "*"

wildcard(x) if {
	is_array(x)
	"*" in x
}

admin_statement(s) if {
	object.get(s, "Effect", "Allow") == "Allow"
	wildcard(object.get(s, "Action", []))
	wildcard(object.get(s, "Resource", []))
}

statements(doc) := doc.Statement if is_array(doc.Statement)

statements(doc) := [doc.Statement] if is_object(doc.Statement)

title_admin_iam := "IAM policy grants full administrative privileges (Action * on Resource *)"

fix_admin_iam := "Grant only the actions and resources the workload needs; see the aws-iam-least-privilege skill."

findings contains f if {
	some r in lib.datas("aws_iam_policy_document")
	some s in object.get(r.values, "statement", [])
	lower(object.get(s, "effect", "Allow")) == "allow"
	"*" in object.get(s, "actions", [])
	"*" in object.get(s, "resources", [])
	f := lib.finding("TFY-AWS-017", r, "high", "baseline", title_admin_iam, fix_admin_iam)
}

findings contains f if {
	some t in ["aws_iam_policy", "aws_iam_role_policy", "aws_iam_user_policy", "aws_iam_group_policy"]
	some r in lib.resources(t)
	policy := lib.val(r, "policy", "")
	is_string(policy)
	policy != ""
	doc := json.unmarshal(policy)
	some s in statements(doc)
	admin_statement(s)
	f := lib.finding("TFY-AWS-017", r, "high", "baseline", title_admin_iam, fix_admin_iam)
}

findings contains f if {
	some t in ["aws_instance", "aws_launch_template"]
	some r in lib.resources(t)
	not lib.unknown(r, "metadata_options")
	md := lib.first(r.values, "metadata_options")
	object.get(md, "http_tokens", "optional") != "required"
	f := lib.finding("TFY-AWS-018", r, "medium", "cis", "Instance metadata service v1 is allowed", "Add metadata_options { http_tokens = \"required\" } to enforce IMDSv2.")
}

findings contains f if {
	some r in lib.resources("aws_efs_file_system")
	lib.known_false(r, "encrypted")
	f := lib.finding("TFY-AWS-019", r, "medium", "cis", "EFS file system is not encrypted at rest", "Set encrypted = true (optionally with kms_key_id).")
}

# S3 disables ACLs on new buckets (object ownership BucketOwnerEnforced, the
# default since April 2023) and rejects ACL writes with
# AccessControlListNotSupported, so the apply fails. Validate, plans and
# security scanners do not see it. A bucket accepts ACLs only with ownership
# controls that allow them.
ownership_controls(bucket) := [oc |
	some oc in lib.resources("aws_s3_bucket_ownership_controls")
	bucket in object.get(oc.refs, "bucket", [])
]

acls_disabled(bucket) if count(ownership_controls(bucket)) == 0

acls_disabled(bucket) if {
	some oc in ownership_controls(bucket)
	some rule in object.get(oc.values, "rule", [])
	object.get(rule, "object_ownership", "") == "BucketOwnerEnforced"
}

title_acl_disabled := "S3 ACL on a bucket that does not accept ACLs"

fix_acl_disabled := "New buckets disable ACLs (object ownership BucketOwnerEnforced, the default since April 2023), so S3 rejects this ACL with AccessControlListNotSupported and the apply fails. Remove the ACL (private is the default and bucket policies control access), or add aws_s3_bucket_ownership_controls with object_ownership = \"BucketOwnerPreferred\" and make the ACL depend on it."

findings contains f if {
	some r in lib.resources("aws_s3_bucket_acl")
	some bucket in object.get(r.refs, "bucket", [])
	startswith(bucket, "aws_s3_bucket.")
	acls_disabled(bucket)
	f := lib.finding("TFY-AWS-021", r, "high", "baseline", title_acl_disabled, fix_acl_disabled)
}

findings contains f if {
	some r in lib.resources("aws_s3_bucket")
	is_string(r.values.acl)
	acls_disabled(r.address)
	f := lib.finding("TFY-AWS-021", r, "high", "baseline", title_acl_disabled, fix_acl_disabled)
}


# Anyone principals: "*" or {"AWS": "*"} in a JSON policy, or an
# aws_iam_policy_document principals block of type AWS or * with the
# identifier *. A Condition can narrow such a statement (for example to one
# organization or one source account), so statements with conditions pass.
json_anyone(p) if p == "*"

json_anyone(p) if {
	is_object(p)
	wildcard(object.get(p, "AWS", []))
}

open_json_statements(policy) := [s |
	is_string(policy)
	policy != ""
	doc := json.unmarshal(policy)
	some s in statements(doc)
	object.get(s, "Effect", "Allow") == "Allow"
	json_anyone(object.get(s, "Principal", {}))
	count(object.get(s, "Condition", {})) == 0
]

open_document(addr) if {
	some d in lib.datas("aws_iam_policy_document")
	d.address == addr
	some s in object.get(d.values, "statement", [])
	lower(object.get(s, "effect", "Allow")) == "allow"
	some p in object.get(s, "principals", [])
	object.get(p, "type", "") in {"AWS", "*"}
	"*" in object.get(p, "identifiers", [])
	count(object.get(s, "condition", [])) == 0
}

# open_policy holds when a resource's policy argument (a JSON string or a
# reference to a policy document) lets any principal in.
open_policy(r, key) if count(open_json_statements(lib.val(r, key, ""))) > 0

open_policy(r, key) if {
	some addr in object.get(r.refs, key, [])
	startswith(addr, "data.aws_iam_policy_document.")
	open_document(addr)
}

# A jsonencode() that refers to other resources (the bucket ARN) is not
# known statically; its source text still shows an anyone principal.
open_policy(r, key) if {
	src := object.get(object.get(r, "source", {}), key, "")
	regex.match(`(?i)principal"?\s*[=:]\s*"\*"|"?aws"?\s*[=:]\s*"\*"|"?aws"?\s*[=:]\s*\[\s*"\*"\s*\]`, src)
	not regex.match(`(?i)condition`, src)
}

findings contains f if {
	some r in lib.resources("aws_iam_role")
	open_policy(r, "assume_role_policy")
	f := lib.finding("TFY-AWS-022", r, "critical", "baseline", "IAM role can be assumed by any AWS account", "Name the principals that may assume the role (an account, a role, a service or a federated identity provider), or narrow the statement with a condition such as aws:PrincipalOrgID or sts:ExternalId.")
}

findings contains f if {
	some t in ["aws_s3_bucket_policy", "aws_sqs_queue_policy", "aws_sns_topic_policy", "aws_kms_key", "aws_ecr_repository_policy", "aws_secretsmanager_secret_policy", "aws_lambda_permission"]
	some r in lib.resources(t)
	t != "aws_lambda_permission"
	open_policy(r, "policy")
	f := lib.finding("TFY-AWS-023", r, "high", "baseline", "Resource policy lets anyone access it (Principal * without a condition)", "Name the principals that need access, or add a condition (aws:SourceArn, aws:SourceAccount, aws:PrincipalOrgID). For a public website, serve it through CloudFront with origin access control instead of a public bucket policy.")
}

# aws_iam_policy_attachment is exclusive: it detaches the policy from every
# user, role and group it does not list, across the account.
findings contains f if {
	some r in lib.resources("aws_iam_policy_attachment")
	sev := policy_attachment_severity(r)
	f := lib.finding("TFY-AWS-025", r, sev, "baseline", "aws_iam_policy_attachment detaches the policy from every other user, role and group", "Use aws_iam_role_policy_attachment, aws_iam_user_policy_attachment or aws_iam_group_policy_attachment for each attachment.")
}

# An AWS managed policy is typically attached elsewhere too.
policy_attachment_severity(r) := "high" if {
	startswith(lib.text(r, "policy_arn"), "arn:aws:iam::aws:policy/")
} else := "medium"

# Container images without a fixed version: no tag, the latest tag, and
# no digest. The same Terraform then runs whatever was pushed last, so two
# deployments of one commit can differ and a rollback does not return to
# the old image.
mutable_image(img) if {
	is_string(img)
	img != ""
	not contains(img, "@sha256:")
	image_tag(img) in {"", "latest"}
}

# image_tag is the tag of an image reference; a registry port
# (registry:5000/app) is not a tag.
image_tag(img) := tag if {
	segments := split(img, "/")
	last := segments[count(segments) - 1]
	contains(last, ":")
	parts := split(last, ":")
	tag := parts[count(parts) - 1]
} else := ""

container_images(r) := [img |
	defs := json.unmarshal(r.values.container_definitions)
	some d in defs
	img := object.get(d, "image", "")
]

title_mutable_image := "Container image has no fixed version (no tag, or latest)"

fix_mutable_image := "Pin the image to a version tag or, better, a digest (repository@sha256:...), so every deployment of the same code runs the same image and a rollback returns to the old one."

findings contains f if {
	some r in lib.resources("aws_ecs_task_definition")
	is_string(r.values.container_definitions)
	some img in container_images(r)
	mutable_image(img)
	f := lib.finding("TFY-AWS-026", r, "medium", "baseline", title_mutable_image, fix_mutable_image)
}

findings contains f if {
	some r in lib.resources("aws_lambda_function")
	mutable_image(object.get(r.values, "image_uri", ""))
	f := lib.finding("TFY-AWS-026", r, "medium", "baseline", title_mutable_image, fix_mutable_image)
}

# Stateful data stores without deletion protection: one destroy, a wrong
# state file or a renamed resource deletes the data. The providers default
# to no protection.
deletion_protection_attr := {
	"aws_db_instance": "deletion_protection",
	"aws_rds_cluster": "deletion_protection",
	"aws_docdb_cluster": "deletion_protection",
	"aws_dynamodb_table": "deletion_protection_enabled",
}

findings contains f if {
	some t, attr in deletion_protection_attr
	some r in lib.resources(t)
	not lib.unknown(r, attr)
	lib.val(r, attr, false) != true
	f := lib.finding("TFY-AWS-027", r, "medium", "baseline", "Database or table has no deletion protection", sprintf("Set %s = true for data that must survive a mistaken destroy (a variable that is true in production keeps test stacks easy to remove).", [attr]))
}

# An RDS database nothing protects: no deletion protection and no final
# snapshot. Its automated backups go with it as well, since
# delete_automated_backups defaults to true. Medium, not high: throwaway
# stacks (sandbox runs, tests) skip the snapshot on purpose, and a static
# rule cannot tell them from production.
findings contains f if {
	some t in {"aws_db_instance", "aws_rds_cluster"}
	some r in lib.resources(t)
	not lib.unknown(r, "deletion_protection")
	lib.val(r, "deletion_protection", false) != true
	not lib.unknown(r, "skip_final_snapshot")
	lib.val(r, "skip_final_snapshot", false) == true
	f := lib.finding("TFY-AWS-028", r, "medium", "baseline", "Destroying the database leaves nothing to restore from", "Keep a final snapshot (skip_final_snapshot = false with final_snapshot_identifier), turn on deletion_protection, and set delete_automated_backups = false so the automated backups outlive the instance.")
}

# Confused deputy: a resource policy that lets an AWS service in by its
# service principal, without naming whose resource may act through it,
# lets that service act on behalf of any account's resource (another
# account's bucket notification, trail or rule can then write here).
# aws:SourceArn, aws:SourceAccount and the organization keys narrow it, as
# do KMS encryption context and ViaService conditions in key policies.
narrowing_condition_key(k) if regex.match(`(?i)^aws:source(arn|account|orgid|orgpaths|vpce?)$`, k)

narrowing_condition_key(k) if regex.match(`(?i)^kms:(encryptioncontext:.*|viaservice|callerservice)$`, k)

narrowed_json(cond) if {
	some _, block in cond
	some k, _ in block
	narrowing_condition_key(k)
}

service_principal(p) if {
	is_object(p)
	some s in as_list(object.get(p, "Service", []))
	endswith(lower(s), ".amazonaws.com")
}

as_list(x) := x if is_array(x)

as_list(x) := [x] if is_string(x)

deputy_json_statements(policy) := [s |
	is_string(policy)
	policy != ""
	doc := json.unmarshal(policy)
	some s in statements(doc)
	object.get(s, "Effect", "Allow") == "Allow"
	service_principal(object.get(s, "Principal", {}))
	not narrowed_json(object.get(s, "Condition", {}))
]

deputy_document(addr) if {
	some d in lib.datas("aws_iam_policy_document")
	d.address == addr
	some s in object.get(d.values, "statement", [])
	lower(object.get(s, "effect", "Allow")) == "allow"
	some p in object.get(s, "principals", [])
	object.get(p, "type", "") == "Service"
	not narrowed_document(s)
}

narrowed_document(s) if {
	some c in object.get(s, "condition", [])
	narrowing_condition_key(object.get(c, "variable", ""))
}

deputy_policy(r, key) if count(deputy_json_statements(lib.val(r, key, ""))) > 0

deputy_policy(r, key) if {
	some addr in object.get(r.refs, key, [])
	startswith(addr, "data.aws_iam_policy_document.")
	deputy_document(addr)
}

deputy_policy(r, key) if {
	src := object.get(object.get(r, "source", {}), key, "")
	regex.match(`(?i)service"?\s*[=:]\s*\[?\s*"[a-z0-9.-]+\.amazonaws\.com"`, src)
	not regex.match(`(?i)aws:source(arn|account|orgid|orgpaths)|kms:(encryptioncontext|viaservice|callerservice)`, src)
}

findings contains f if {
	some t in ["aws_s3_bucket_policy", "aws_sqs_queue_policy", "aws_sns_topic_policy", "aws_kms_key", "aws_sqs_queue", "aws_sns_topic", "aws_secretsmanager_secret_policy", "aws_ecr_repository_policy"]
	some r in lib.resources(t)
	deputy_policy(r, "policy")
	f := lib.finding("TFY-AWS-029", r, "medium", "baseline", "Resource policy lets an AWS service in without saying whose resource may use it (confused deputy)", "Add a condition that names the source: aws:SourceArn with the ARN of the trail, rule, bucket or topic that acts, or aws:SourceAccount with your account id (for KMS keys, kms:EncryptionContext or kms:ViaService).")
}

# A Lambda permission for a service principal without source_arn or
# source_account lets that service invoke the function for any account's
# resource.
findings contains f if {
	some r in lib.resources("aws_lambda_permission")
	endswith(lower(lib.val(r, "principal", "")), ".amazonaws.com")
	not lib.unknown(r, "source_arn")
	not lib.unknown(r, "source_account")
	lib.val(r, "source_arn", "") == ""
	lib.val(r, "source_account", "") == ""
	not lib.unknown(r, "principal")
	f := lib.finding("TFY-AWS-030", r, "medium", "baseline", "Lambda permission lets a service invoke the function for any account's resource (no source_arn)", "Set source_arn to the ARN of the API, rule, bucket or topic that invokes the function (for an API: its execution_arn followed by /*), and source_account for S3, whose bucket ARNs do not name the account.")
}
