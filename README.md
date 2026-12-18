<p align="center">
  <picture>
    <source media="(prefers-color-scheme: light)" srcset="assets/logo-light.svg">
    <img alt="Terrafy" src="assets/logo-dark.svg" width="560">
  </picture>
</p>

<p align="center">
  <b>The Terraform coding agent.</b><br>
  An open source agent for your terminal that writes, checks, secures and safely tests infrastructure code for AWS, Azure and Google Cloud.
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="docs/usage.md">Usage</a> ·
  <a href="docs/features.md">Features</a> ·
  <a href="docs/configuration.md">Configuration</a> ·
  <a href="docs/policies.md">Policies</a> ·
  <a href="docs/architecture.md">Architecture</a>
</p>

<p align="center">
  <img alt="Terrafy builds an EC2 web server in an empty folder, validates it, deploys it to the local AWS emulator, destroys it again and passes its quality gate" src="assets/demo.gif" width="820">
</p>

## Why

General coding agents write Terraform from memory, but provider schemas change with every release. In studies of model-written Terraform, 94.5% of technical failures were schema errors [[F1]](https://arxiv.org/abs/2512.14792), about 90% of generated configurations passed `terraform validate` whether or not they did what was asked [[B5]](https://arxiv.org/abs/2604.02382), and the code had 3.2 to 3.9 times the vulnerability density of human templates [[B7]](https://arxiv.org/abs/2608.28021). Terrafy is a full coding agent whose tools and guard rails are built for Terraform and OpenTofu.

## What it does

- **Grounded in your provider version.** Every file is checked against the exact schema in your lock file before `terraform validate` runs.
- **A quality gate before every answer.** Validate, an offline plan with mocked providers, a destroy check, structure checks, 58 Rego policies, TFLint and Trivy. Terrafy keeps working until blocking findings are fixed and says so when some remain.
- **Real deployments without a real cloud.** `sandbox_apply` applies a copy of the module to a local AWS emulator in Docker, runs your checks against it and destroys it.
- **Plans you can read.** Blast radius, forced replacements, `moved` blocks for renames, drift, and the cost change with Infracost.
- **Big states split safely.** `terrafy split envs/prod --move module.db --to envs/db` moves part of a root module into a new one with `removed` and `import` blocks and proves that neither state changes.
- **Plans without credentials.** `terrafy diff --base origin/main` shows what a change does to every object, for any cloud, without credentials or state. A refactor proves that it only moves objects; a dropped tag, a reference to the wrong object or a missing `moved` block shows with the arguments it changes.
- **From a diagram.** `@architecture.png` in a prompt lets the model see the image, so a diagram or a whiteboard photo becomes Terraform that passes the gate.
- **Provider upgrades without guesswork.** `terrafy upgrade aws --to 6` lists what the new version breaks in your code before anything changes, with the provider's upgrade guide; `/upgrade aws 6` makes the changes.
- **Safe by default.** No real `apply` unless you switch to the cloud target and confirm each one by typing. Reaching outside the project always asks, and state files and credentials are protected.
- **Any model.** Anthropic (Claude Opus 5.5 by default), DeepSeek, OpenAI, Gemini, Mistral, OpenRouter, Groq and xAI, or local models through Ollama, LM Studio or vLLM.
- **Pull requests and CI.** `/pr` opens a pull request with the blast radius and the gate result, `/checks` fixes failing CI from its logs, `/issue` works on an issue, `/ci` sets up GitHub Actions with OIDC and pinned actions, and `@terrafy` in a comment lets Terrafy fix a pull request in CI.
- **A complete agent.** Files, shell, web search, sub-agents, `/goal`, MCP servers, hooks and 25 Terraform skills.

[All features](docs/features.md)

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/SomnaiseResearch/terrafy/main/scripts/install.sh | sh
```

The script installs the latest release for macOS or Linux after checking it against the release's checksums. With Go 1.26: `go install github.com/SomnaiseResearch/terrafy/cmd/terrafy@latest`. Windows archives are on the [releases page](https://github.com/SomnaiseResearch/terrafy/releases).

Terrafy needs `terraform` or `tofu` on the PATH. Docker enables the sandbox. `terrafy doctor` shows what else it found.

Update with `terrafy update`: it installs the latest release in place of the running binary after checking it against the release's checksums and making sure it runs. `terrafy update --check` only says whether there is one, and `/update` updates from inside the interface. The interface mentions a new release once a day; `TERRAFY_NO_UPDATE_CHECK=1` turns that off.

## Quick start

```sh
cd my-infrastructure
terrafy
```

The first start asks whether you trust the folder and sets up a model: pick a provider, paste its API key (saved in `~/.terrafy/credentials.toml`, readable only by you) and choose a model. Then describe what you want:

> Create a private S3 bucket for application logs in eu-central-1 with a 90 day expiry, and prove that it deploys in the sandbox.

`shift+tab` switches between normal, accept edits, plan and auto mode, `/` lists the commands and `/settings` changes everything else. For one prompt in a script: `terrafy -p "..."`. More in [docs/usage.md](docs/usage.md).

## Desktop app (beta)

The same agent in a window of its own, next to the terminal: projects and their conversations in a sidebar, the
agent's steps folded under the answer, diffs, the quality gate and the task list in a side panel, approvals as
sheets. It shares projects, conversations and settings with `terrafy`. Build it with `desktop/build.sh`; see
[desktop/README.md](desktop/README.md).

## Without a model

The Terraform tools also run as plain commands, for example in CI:

```sh
terrafy check modules/network                # the quality gate; exit 2 on blocking findings
terrafy scan --format sarif > terrafy.sarif  # for GitHub code scanning
terrafy plan modules/app                     # blast radius and moved block hints
terrafy plan envs/prod --exclude module.legacy  # everything else; what depends on it is left out and named
terrafy diff envs/prod --base origin/main    # what the branch does to every object, no credentials needed
terrafy review --base origin/main            # gate the modules a branch changed
```

A GitHub Action, a pre-commit hook and a Docker image are included, see [docs/usage.md](docs/usage.md#use-it-without-a-model).

## In another agent

`terrafy mcp serve` offers the same checks to Claude Code, Cursor or Codex over MCP, so their model writes the Terraform and Terrafy checks it:

```sh
claude mcp add terrafy -- terrafy mcp serve
```

## Evaluation

`terrafy eval` compares Terrafy with a generic coding agent that uses the same model and harness. Results with DeepSeek Flash ([details](evals/results/README.md)):

| | Terrafy | Generic agent |
|---|---|---|
| All tasks pass every check (five rounds at low reasoning effort) | 193/193 | 168/193 |
| Web servers on AWS, Azure and Google Cloud that keep SSH closed to the internet | 38/38 | 10/32 |
| Refactors of existing infrastructure that keep every object | 84/84 | 72/84 |

## Status

Terrafy is young. Everything described here is implemented and tested, but expect rough edges and read every plan before you apply it. See [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md) and the [Code of Conduct](CODE_OF_CONDUCT.md). Apache License 2.0, see [LICENSE](LICENSE).
