# Contributing to Terrafy

Thank you for helping. Terrafy is a single Go binary; everything you need to build and test it is in this repository.

## Setup

- Go 1.26 or later, and `terraform` or `tofu` on the PATH.
- Optional: Docker for the sandbox tests, and `tflint`, `trivy`, `checkov` for the scanner tests.

`AGENTS.md` lists the build, format, vet and test commands, the opt-in integration tests, the project layout and the conventions. It is written for coding agents, and it is the guide for people too.

## Before you open a pull request

- `gofmt -l cmd internal scripts` prints nothing, `go vet ./...` and `go test -race ./...` pass.
- One logical change per commit, with a Conventional Commit message (`feat:`, `fix:`, `docs:`, `test:`).
- New policy rules come with a test case and a line in `docs/policies.md`; new evaluation tasks with a reference solution that passes `TestTaskIntentsHaveTeeth`.
- Changes to permissions, protected paths or the sandbox explain in the pull request what they allow that was refused before, or the other way round.

## Evaluations

`terrafy eval` runs real models and costs money. Run the tasks your change touches (`--only`), and include the report's summary and its Tool errors section in the pull request when the change affects the agent's behavior.
