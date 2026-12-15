---
name: terraform-testing
description: "Write and run terraform test files (.tftest.hcl) with plan runs, mock providers and overrides so modules are tested without touching real clouds."
---
# Testing with terraform test

Available since Terraform 1.6; `mock_provider`, `override_resource`, `override_data` and `override_module` since 1.7. OpenTofu supports the same file format with `tofu test`.

## Safety first
A `run` block executes `command = apply` by default, which creates real resources. Terrafy's `tf_test` asks for approval when a run would apply against real providers. Prefer:
- `command = plan` for logic and validation tests, and
- `mock_provider "<name>" {}` so applies run against generated fake values.

## Example
```hcl
# tests/bucket.tftest.hcl
mock_provider "aws" {}

variables {
  name = "logs"
}

run "names_are_prefixed" {
  command = plan

  assert {
    condition     = startswith(aws_s3_bucket.this.bucket, "acme-")
    error_message = "bucket names must start with the company prefix"
  }
}

run "rejects_invalid_retention" {
  command = plan
  variables {
    retention_days = 0
  }
  expect_failures = [var.retention_days]
}
```

## Patterns
- `override_data` gives data sources fixed values (account IDs, AZ lists) so plans are deterministic.
- With mock providers, computed attributes get generated values; set them with `mock_resource` defaults when assertions depend on them.
- One test file per behavior area; name runs after what they prove.
- Test validation rules with `expect_failures`.
- Keep tests offline: no real credentials in CI test jobs.

## Run
`tf_test` with the module directory; `filter` limits to one file.

## Do the tests catch mistakes?

Passing tests prove little until they fail on a broken module. `tf_test_mutate` makes mutants of the module (a CIDR opened to 0.0.0.0/0, a security boolean flipped, a variable validation removed), runs the tests on each in a scratch copy and reports the mutation score and the survivors. Add an assertion for every survivor that matters (`assert { condition = aws_db_instance.this.storage_encrypted }` in a plan run, `expect_failures = [var.env]` for a validation) and run it again; leave a survivor only when the setting does not matter, and say why.

