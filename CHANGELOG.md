# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] - 2026-12-15

The first release.

### Added

- An agent for the terminal that takes the whole screen: the conversation scrolls back to the header, the input stays
  at the bottom, a command menu opens on `/`, `shift+tab` cycles the permission modes (normal, accept edits, plan,
  auto), `/settings` changes every setting, and the first start sets up the model and its API key.
- Grounding in the provider version of the lock file: schema lookups, a schema check of every written file before
  `terraform validate`, and registry documentation for the same version.
- A quality gate before every answer: schema, validate, an offline plan with mocked providers, a destroy check against
  the state, structure checks, 53 Rego policies (42 implement CIS Foundations Benchmark controls), TFLint and Trivy,
  with Checkov and KICS on request.
- Plans with a blast radius, the attributes that force replacements, `moved` block hints, drift and the monthly cost
  change from Infracost.
- Deployments to a local AWS emulator in Docker (Floci, the AWS Emulator, moto or LocalStack), verified and destroyed
  again.
- Read-only cloud context, import discovery for AWS, Azure and Google Cloud, Terragrunt units, and markers for modules
  that run in HCP Terraform.
- Goals confirmed by an independent check, sub-agents, self-managed context, 23 built-in skills, custom slash commands,
  hooks in the Claude Code format and MCP servers.
- Safety: real applies only with the `cloud` target and a typed confirmation for each; protected paths for state and
  credentials; a project boundary that asks in every mode; the terraform guard for scripted runs; a shell sandbox on
  macOS; project configuration that can only make Terrafy stricter until the project is trusted.
- Models from Anthropic, DeepSeek, OpenAI, Gemini, Mistral, OpenRouter, Groq, xAI, Together and Fireworks, and local
  models through Ollama, LM Studio and vLLM.
- Web search without an API key through free search services, with Brave, Tavily, Exa and SearXNG as keyed or
  self-hosted options.
- Commands for CI that need no model (`check`, `scan` with SARIF output, `plan`, `review`, `graph`,
  `import discover`, `schema`, `docs`, `sandbox`), a GitHub Action, a pre-commit hook and a Dockerfile.
- `terrafy eval`, which compares Terrafy with a generic coding agent on 43 Terraform tasks.

[Unreleased]: https://github.com/SomnaiseResearch/terrafy/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/SomnaiseResearch/terrafy/releases/tag/v0.1.0
