---
name: opentofu
description: "Work with OpenTofu instead of Terraform: tofu CLI, compatibility, OpenTofu-only features such as state encryption, provider for_each and -exclude."
---
# OpenTofu

OpenTofu is the open source (MPL 2.0) fork of Terraform 1.5. Configurations, providers and the JSON formats are largely compatible; the binary is `tofu`. Terrafy detects it automatically (or set `terraform.binary = "tofu"`).

OpenTofu-only features (check the installed version):
- State and plan encryption (1.7): `terraform { encryption { ... } }` with key providers such as AWS KMS, GCP KMS or PBKDF2.
- `for_each` on provider blocks for multi-region setups and `-exclude` for plans and applies (1.9).
- OCI registries for providers and modules (1.10), the `enabled` meta-argument (1.11).

Watch out:
- Features added to Terraform after the fork (for example some newer blocks and CLI commands) may not exist in OpenTofu, and the reverse. Check the version and the OpenTofu docs before using a newer block.
- Provider and module registry: OpenTofu uses registry.opentofu.org, which mirrors most public providers.
- Lock files record checksums per registry; switching between terraform and tofu may need `init -upgrade`.
