# Governance

Terrafy is an open-source project stewarded through the [SomnaiseResearch GitHub organisation](https://github.com/SomnaiseResearch).
This file governs the source tree, the releases and the GitHub Action published from it.

## Roles

- **Contributors** report issues, improve the code, the policy pack, the skills, the evaluation tasks and the
  documentation, review proposals and submit work under the DCO.
- **Reviewers** are trusted contributors who give substantive review without merge access.
- **Maintainers** have write access and are accountable for scope, review quality, releases, security response and
  moderation.

Repository permissions and [`.github/CODEOWNERS`](.github/CODEOWNERS) are the source of truth for current authority. The
project starts in a founding-maintainer phase; maintainers should share review and release access as sustained
contributors emerge.

## Decisions

Routine, compatible changes use lazy consensus through issues and pull requests. Open a proposal first for:

- a breaking change to the command line, the configuration, policy rule IDs or the inputs of the GitHub Action;
- a new runtime dependency, network integration or model provider;
- a change to a trust boundary: permission modes and rules, protected paths, the shell sandbox, the terraform guard,
  the cloud target or what the sandbox may apply;
- a change to what is sent to model providers or other services;
- a change to the severity or the blocking behavior of policy rules;
- a claim about evaluation results in the README or the documentation;
- licensing, governance or contribution-policy changes.

A proposal describes the problem, alternatives, compatibility and migration impact, security effects and a rollback.
Consensus is sought but does not require unanimity; if agreement is not possible, maintainers record the decision and
its reasons. Security discussions may stay private until disclosure is safe.

## Branches and review

`main` is the only long-lived branch. Work happens on short-lived branches merged through pull requests that pass the
required checks: CI, CodeQL, dependency review, the security scans, DCO and CLA. Force pushes to `main` and moving
release tags are not allowed.

Once two active maintainers exist, a substantive change needs approval from a maintainer who is not its author. During
the founding phase, the founding maintainer may merge after all checks pass and a self-review is recorded on the pull
request.

## Policy rules and evaluation claims

A policy rule names its source: the CIS Foundations Benchmark control it implements, or the provider documentation of
the behavior it catches. A rule that blocks comes with a failing and a passing test configuration. Evaluation numbers
in the README and the documentation come from reports in `evals/results` that anyone can rerun with `terrafy eval`.

## Releases

Only maintainers with release permission create tags. A release comes from a reviewed commit on `main`, passes all
checks and carries changelog entries. Tags are immutable; a failed release is replaced by a new version. The GitHub
Action is published from the same tags.

## Scope

The repository contains everything needed to build and run Terrafy: the agent, the Terraform engine, the policy pack,
the skills, the evaluation and the GitHub Action. There is no hosted edition. Apache-2.0 permits commercial use.

## Contributions and amendments

Contributions are accepted under Apache-2.0 with a per-commit [Developer Certificate of Origin](DCO) sign-off and the
public acceptance of the [Contributor License Agreement](CLA.md). Governance changes need a public issue and pull
request describing their impact.
