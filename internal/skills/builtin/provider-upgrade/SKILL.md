---
name: provider-upgrade
description: "Upgrade a provider across major versions (for example hashicorp/aws 5 to 6, azurerm 3 to 4, google 6 to 7) without surprise replacements."
---
# Upgrading providers

1. Find the current constraint and locked version (`tf_map`, `.terraform.lock.hcl`).
2. Run `tf_upgrade` with the provider and the target (for example to=6) for each module that uses it. It checks the code against the schemas of both versions and lists what the target breaks (removed resource types and arguments, newly required or read-only arguments), the deprecations, and the provider's upgrade guide.
3. Read that guide with `tf_docs` with kind=guide; guides are named like `version-6-upgrade` (aws), `4.0-upgrade-guide` (azurerm), `version_7_upgrade` (google). It names replacements and the behavior changes no schema shows. If tf_upgrade found no guide, search with `web_search` for "terraform provider <name> upgrade guide <version>".
4. Change the constraint (for example `~> 6.0`), then `tf_init` with upgrade=true to update the lock file.
5. Fix code until `tf_validate` passes; schema check notes after each edit point at unknown and deprecated arguments.
6. `tf_plan`: the goal is no changes. Replacements or destroys mean a default changed or an argument moved to a separate resource; fix the code, do not accept the replacement.
7. Upgrade one major version at a time.

Notes:
- azurerm 4 requires `subscription_id` in the provider block (or ARM_SUBSCRIPTION_ID) and renamed several arguments.
- AWS provider 4 split aws_s3_bucket into separate resources (versioning, encryption, policy, ...); later versions removed the old inline arguments.
- Do not turn an inline `acl = "private"` into an `aws_s3_bucket_acl`: new buckets disable ACLs (object ownership BucketOwnerEnforced, the default since April 2023), so S3 rejects any ACL write with AccessControlListNotSupported and the apply fails. Drop the ACL (private is the default) and keep access in bucket policies; only when ACLs are really needed (for example CloudFront standard logging) add `aws_s3_bucket_ownership_controls` with `BucketOwnerPreferred` and make the ACL depend on it. TFY-AWS-021 flags this.

## Module upgrades
Registry modules break callers as providers do. `tf_module_upgrade` without arguments lists the module calls that are behind; with `module` (and `to`) it compares the interface of both versions against the call: inputs the call sets that are removed or retyped, new required inputs, outputs the code reads that are gone, defaults the call relies on that change, and provider requirements the lock file does not meet (upgrade the provider first). Fix those, raise the version, and read the gate's virtual plan: a module upgrade that replaces a database or a NAT gateway shows there. Upgrade one major version at a time when the module's changelog has many breaking entries.
