# Contributing to Terrafy

Thank you for helping. Bug fixes, tests, policy rules, skills, evaluation tasks, documentation and well-bounded
features are all welcome.

All participation follows the [Code of Conduct](CODE_OF_CONDUCT.md). Report vulnerabilities privately as described in
[SECURITY.md](SECURITY.md).

## Where to start

- **Pick an issue** labelled [`good first issue`](https://github.com/SomnaiseResearch/terrafy/labels/good%20first%20issue)
  or [`help wanted`](https://github.com/SomnaiseResearch/terrafy/labels/help%20wanted).
- **Improve the policy pack.** Rules live in `internal/policy/rules/*.rego`; [docs/policies.md](docs/policies.md)
  explains how they are written and tested.
- **Write a skill.** Built-in skills are Markdown playbooks in `internal/skills/builtin/<name>/SKILL.md`.
- **Add an evaluation task** in `evals/tasks` with a reference solution.

Small fixes can go straight to a pull request. Open an issue or a discussion first for a new dependency, a new network
integration or model provider, a change to a trust boundary (permissions, protected paths, the shell sandbox, the
terraform guard) or a change to the severity of policy rules.

## Claim an issue before you build it

Comment `/claim` (the whole comment) on an open, unclaimed issue. A bot assigns you and adds the `claimed` label.
`/unclaim` hands it back. One claim per issue, at most three open claims per person, and a claim expires after 14 days
without activity.

## Three gates for every contribution

1. **Sign off every commit** with `git commit -s`. The sign-off certifies the [Developer Certificate of Origin](DCO).
2. **Accept the CLA** by posting the sentence from [CLA.md](CLA.md) as a standalone comment on your pull request.
3. **Pass the checks.** CI, CodeQL, dependency review and the security scans run on every pull request.

Use Conventional Commit subjects (`feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`) and keep each pull request
focused. Fill in every section of the pull-request template.

## Local setup

Requirements: Go 1.26 or later and `terraform` or `tofu` on the PATH. Optional: Docker for the sandbox tests, and
`tflint`, `trivy` and `checkov` for the scanner tests.

```console
git clone https://github.com/SomnaiseResearch/terrafy
cd terrafy
go build -o terrafy ./cmd/terrafy
./terrafy doctor
```

[AGENTS.md](AGENTS.md) lists the build, format, vet and test commands, the opt-in integration tests, the project
layout and the conventions. It is written for coding agents, and it is the guide for people too.

## Checks

```console
gofmt -l cmd internal scripts   # prints nothing
go vet ./...
go test -race ./...
```

## Engineering standards

- Code, comments, commits and documentation in English; no en or em dashes in user-facing text.
- One logical change per commit.
- New policy rules come with a test case and a line in `docs/policies.md`; new evaluation tasks with a reference
  solution that passes `TestTaskIntentsHaveTeeth`.
- Changes to permissions, protected paths or the sandbox explain in the pull request what they allow that was refused
  before, or the other way round.
- When dependencies change, regenerate the notices with `go run ./scripts/notices > THIRD_PARTY_NOTICES.md`.

## Evaluations

`terrafy eval` runs real models and costs money. Run the tasks your change touches (`--only`), and include the
report's summary and its Tool errors section in the pull request when the change affects the agent's behavior.

## Pull-request evidence

State the problem and the chosen behavior, the exact validation commands, the compatibility impact and the security
effects. Include terminal screenshots or recordings for interface changes, made with synthetic projects and without
real credentials.
