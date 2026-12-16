---
name: module-authoring
description: "Write or refactor a reusable Terraform module with a clean interface, typed and validated variables, outputs, version constraints, examples and docs."
---
# Writing a reusable module

## Layout
```
modules/<name>/
  main.tf          # resources
  variables.tf     # inputs, each with type, description, validation where useful
  outputs.tf       # outputs, each with description; sensitive = true where needed
  versions.tf      # terraform { required_version, required_providers }
  README.md        # usage, inputs, outputs (terraform-docs can generate tables)
  examples/basic/  # a minimal root module that calls this module
  tests/           # *.tftest.hcl (see the terraform-testing skill)
```

Existing resources that should become a module: `tf_extract_module` moves them with moved blocks and proves that nothing but moves happens; then shape the new module by these rules.

## Rules
- A module declares `required_providers` with a source and a minimum version (`>= 6.0`), but no `provider` blocks. Root modules configure providers and pin tighter (`~> 6.0`).
- Inputs: prefer a few well-typed objects over dozens of flat strings when values belong together. Use `optional()` attributes with defaults in object types for optional fields.
- Validate inputs (`validation` blocks) for things that would otherwise fail late at apply: CIDR format, allowed values, name length.
- Do not hardcode regions, account IDs, AMI IDs or ARNs; take them as inputs or look them up with data sources.
- Expose identifiers consumers need (IDs, ARNs, names, endpoints) as outputs. Mark secrets `sensitive = true`.
- Use `for_each` keyed by stable names for collections; `count` only for on/off toggles (`count = var.enabled ? 1 : 0`).
- Keep resource names inside a module short and stable; renaming them later needs `moved` blocks in this module.
- Tagging: accept a `tags` map and merge it (`merge(var.tags, {...})`); AWS root modules should prefer provider `default_tags`.

## Before you finish
1. `tf_validate` the module and the example. In root modules that call registry or git modules, run `tf_pin`: tags can move and the lock file does not lock modules.
2. `scan` the module; fix findings in the module so every consumer gets secure defaults.
3. If tests exist, run `tf_test`.
4. Run `tf_module_docs` so the README's reference (inputs, outputs, requirements, diagram) matches the code.
