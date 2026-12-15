---
name: terragrunt
description: "Work in Terragrunt repositories: units with a shared root.hcl, dependency blocks with mock outputs, generate blocks for providers and backends, inputs, and planning many units at once."
---
# Terragrunt

## Layout
- A unit is a directory with a `terragrunt.hcl` that deploys one module instance. Units include the shared settings with `include "root" { path = find_in_parent_folders("root.hcl") }` (older repositories use a root `terragrunt.hcl`).
- The root file holds `remote_state` (backend and per-unit key, usually `path_relative_to_include()`) and `generate` blocks that write `provider.tf` and `backend.tf` into each unit.
- Environment settings live in files such as `env.hcl` or `region.hcl`, read with `read_terragrunt_config(find_in_parent_folders("env.hcl"))` in `locals`.
- `terraform { source = "git::https://example.com/modules.git//vpc?ref=v1.4.0" }` or a relative path. Pin remote sources to a tag.

## Inputs and dependencies
- `inputs = { ... }` reach the module as variables. Terragrunt does not check types, so the module's `variable` types and validations are what catch mistakes.
- `dependency "vpc" { config_path = "../vpc" }` and `dependency.vpc.outputs.vpc_id` wire units together.
- Give dependencies `mock_outputs` with `mock_outputs_allowed_terraform_commands = ["validate", "plan"]`, so units validate and plan before their dependencies exist. Never allow mocks for apply.

## Changing a Terragrunt repository
- Change the module (the `source`) or the unit's `terragrunt.hcl`, never the copies under `.terragrunt-cache`; they are regenerated. Keep `.terragrunt-cache` in `.gitignore`.
- Files written by `generate` blocks are overwritten on every run. Change the `generate` block instead.
- Renaming or moving a unit changes its state key. Move the state with the backend's tools or keep the key stable, otherwise the next plan creates everything again.
- `moved` blocks go into the module, as in plain Terraform. They take effect in every unit that uses it.

## Running
- In one unit: `terragrunt plan` or `terragrunt validate`. Terrafy's tf_plan and tf_validate do this for you when the directory is a unit.
- Many units in dependency order: `terragrunt run --all plan` (older versions: `terragrunt run-all plan`). Read every unit's plan; one replacement hides easily among many units.
- `run_cmd`, `before_hook` and `after_hook` run programs on every plan. Terrafy asks before running a unit that uses them. Keep them out of new code unless the team already relies on them.
