---
name: sandbox-testing
description: "Prove that a configuration really deploys by applying it against the local AWS emulator with sandbox_apply, with verification commands, and interpret emulator gaps."
---
# Sandbox testing

`validate` and `plan` cannot catch everything: invalid combinations of arguments, missing permissions between services and ordering problems often show only at apply. `sandbox_apply` applies a copy of the module to a local AWS emulator in Docker and destroys it again. Real accounts are never touched: the provider is pinned to the emulator account and real credentials are removed from the environment.

## Use it
- After the module validates and scans clean, run `sandbox_apply` on the root module.
- Pass required variables with `vars`.
- Add `verify` commands that check behavior, not just existence, for example:
  - `aws s3api get-bucket-encryption --bucket NAME`
  - `aws s3api get-public-access-block --bucket NAME`
  - `aws dynamodb describe-table --table-name NAME --query Table.SSEDescription`
  - `aws sqs get-queue-attributes --queue-url URL --attribute-names All`
  The aws CLI in verify commands is already pointed at the emulator.
- When the user needs the role a pipeline (CI) uses to deploy the module, run `sandbox_apply` with `iam: true`: the provider's requests during apply, a second plan and destroy are recorded, and the AWS service reference names the actions that authorize each one. The result is a read-only plan role, an apply role and a destroy role. Resources are `*`: scope them to the module's ARNs, and say that a real account can need more (KMS for encrypted resources, iam:PassRole).

## Engines
- `aws-emulator`: the official AWS Emulator. Known open gaps: aws_s3_bucket fails with hashicorp/aws 6.23.0 and later (S3 Control host prefix), aws_security_group fails on the default egress rule.
- `floci` and `moto`: alternative emulators; try them when the official one hits a gap.
- An emulator failure on an API it does not implement is an emulator gap, not a bug in the code. Say so, and do not change correct code to please an emulator.

## Azure and Google Cloud
The sandbox emulates AWS only. For azurerm and google modules write `terraform test` files with `mock_provider` (terraform-testing skill).

## Changes to deployed modules
A plan of the change alone does not show what applying it to infrastructure that exists does. `sandbox_rehearse` deploys the module as it was (the start of the turn, a git revision, or HEAD) in the emulator, applies the change on top, plans again and destroys everything. Use it for renames of stateful resources, changes to arguments that may force a replacement, and provider upgrades; report the replacements and failures it finds.
