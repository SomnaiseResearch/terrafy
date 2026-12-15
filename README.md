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
  <a href="#quick-start">Quick start</a> ·
  <a href="docs/configuration.md">Configuration</a> ·
  <a href="docs/policies.md">Policies</a> ·
  <a href="docs/architecture.md">Architecture</a>
</p>

<p align="center">
  <img alt="Terrafy opens full screen in an empty folder, switches to auto mode with shift+tab and builds an EC2 web server with nginx: it writes the module with port 80 open and no SSH, IMDSv2 and an encrypted volume, validates it, deploys it to the local AWS emulator and destroys it again, and the quality gate passes (DeepSeek Flash at low effort, 3x speed)" src="assets/demo.gif" width="820">
</p>

<p align="center">
  <img alt="A Terrafy session with a goal: count switched to for_each with moved blocks, an offline plan against the state shows three moves and no destroys, the quality gate passes and the goal check confirms it" src="assets/session.png" width="820">
</p>

---

## Why another coding agent

General coding agents write Terraform from memory, and memory is the problem. Provider schemas change with every release. Studies of model-written Terraform found that:

- 94.5% of technical failures were schema errors such as arguments that do not exist [[F1]](https://arxiv.org/abs/2512.14792);
- about 90% of generated configurations pass `terraform validate` whether or not they do what was asked [[B5]](https://arxiv.org/abs/2604.02382);
- generated infrastructure code had 3.2 to 3.9 times the vulnerability density of human templates [[B7]](https://arxiv.org/abs/2608.28021).

Repair loops add problems of their own. Some fixes only silence the scanner [[S13]](https://arxiv.org/abs/2606.26590), and some add new security regressions [[S15]](https://arxiv.org/abs/2608.13404).

Terrafy is built around these findings. It is a complete coding agent with files, shell, web, sub-agents, MCP, hooks and skills. Its tools, prompts and guard rails are designed for Terraform and OpenTofu.

## What it does

- **Grounded in your provider version.**
  - `tf_schema` reads the exact schema of the provider version in your lock file.
  - Every file Terrafy writes is checked against that schema before `terraform validate` runs, with "did you mean" suggestions.
  - `tf_docs` fetches the registry documentation for the same version.
- **A quality gate before every answer.** When a turn changed `.tf` files, Terrafy checks them with:
  - the provider schema and `terraform validate`;
  - a destroy check: objects the change would destroy or replace, compared with the local state, the last commit or the start of the turn, with the `moved` blocks to add;
  - structure checks: version pins, typed and documented variables and outputs, no providers in child modules, naming;
  - an offline plan with mocked providers, which needs no credentials and works for every cloud;
  - the built-in policy pack, TFLint and Trivy (Checkov and KICS on request);
  - optionally a deployment of AWS root modules in the local sandbox, applied and destroyed again (`gate.deploy`).

  The interface shows the stages live. Terrafy keeps working until blocking findings are fixed, for at most three rounds by default, and says so when findings remain. Files written by shell commands, sub-agents and MCP tools are checked too, and a file that failed a check is checked again until it passes.
- **Security that serves the goal.**
  - 53 Rego policies run in process. 42 of them implement a CIS Foundations Benchmark control; the others catch configurations the cloud rejects at apply time (an S3 ACL on a bucket that disables ACLs), secrets or credentials written into the code, roles anyone can assume, and authoritative IAM resources that remove grants made elsewhere. Trivy, Checkov, KICS and TFLint join when installed, and their findings are merged.
  - IAM action names are checked against the AWS service reference, so an invented action such as `s3:DeleteBucketOwnershipControls` (an API operation; the action is `s3:PutBucketOwnershipControls`) is caught before it fails with AccessDenied. `aws_iam_actions` looks actions up while the agent writes the policy.
  - Functional errors come first and high findings block. Medium and low findings are suggestions.
  - Conflicts with explicit requirements get a suppression with a reason, not a silent "fix". Secrets in code are the exception: they cannot be suppressed.
  - Scanner ratings that would bend the design are calibrated, such as open egress, which Trivy rates critical.
- **Honest fixes.** Suppressions need a reason, and findings that appear after a fix are flagged as possible regressions.
- **Plans you can read.** `tf_plan` saves the plan and computes a rule-based blast radius:
  - deletes, and replacements with the attributes that force them;
  - changes to IAM, network and data resources;
  - exact `moved` blocks for renames and count to for_each switches;
  - drift rated by what the next apply would undo;
  - the monthly cost change when [Infracost](https://www.infracost.io) is installed.

  Without cloud credentials it plans offline against a local state file.
- **Real deployments without a real cloud.** `sandbox_apply` applies a copy of the module to a local AWS emulator in Docker and runs your verification commands against it. Supported emulators are Floci (the default), the official AWS Emulator, moto and LocalStack. Real credentials are removed from the environment.
- **Read-only cloud context.** `cloud_context` uses the aws, az and gcloud CLIs to look up identities, inventories and single resources, for references to existing infrastructure.
- **Imports at scale.** `import_discover` finds existing objects (AWS by resource type, an Azure resource group, a Google Cloud project) and writes import blocks for them; Terraform then generates the configuration, which Terrafy cleans until the plan shows only imports.
- **Self-managed context.** After each turn the model sees a meter line. It prunes and summarizes its own history with a `context` tool; whatever it removes is archived and can be recalled by id, and emergency compaction is the fallback.
- **Goals.** `/goal <what must be true>` or `--goal` keeps Terrafy working across turns until an independent check confirms the goal from evidence in the conversation, within a round budget; `goal_model` lets a second model do that check.
- **Pull request reviews.** `terrafy review` gates the modules a branch changed, warns about objects the branch would destroy, draws each module as a Mermaid graph, and comments on the pull request (`--post`, one comment that it updates).
- **Terragrunt and HCP Terraform.** Terragrunt units are planned and validated with terragrunt; modules that run in HCP Terraform are marked for the agent.
- **Sub-agents.** The `task` tool delegates exploration and independent reviews to sub-agents with a fresh context and read-only tools.
- **A guide for every project.** `terrafy init` collects facts from the files (modules, backends, versions, conventions, tooling) and writes an `AGENTS.md` that Terrafy and other coding agents follow.
- **Your choice of model.**
  - Anthropic, with Claude Opus 5.5 as the default.
  - DeepSeek, OpenAI, Gemini, Mistral, OpenRouter, Groq, xAI, Together and Fireworks.
  - Local models through Ollama, LM Studio or vLLM.
- **Extensible.**
  - 23 built-in Terraform skills and custom slash commands.
  - Hooks compatible with Claude Code.
  - MCP servers, for example the HashiCorp Terraform MCP server.
  - Your own Rego policies.
- **Safe by default.**
  - Permission modes, allow and deny rules, and protected paths for state and credentials, also for shell commands that name such a file.
  - Reaching outside the project asks in every mode, so an agent cannot search your other projects, temporary files or containers on its own.
  - On macOS, shell commands run in a sandbox that cannot read Terraform state or private keys, even when a script builds the path at run time.
  - A terraform guard checks every `terraform`, `tofu` and `terragrunt` that a shell command starts, also from a script or a Makefile: a scripted `apply` is refused like a typed one.
  - Hidden text in repository files is made visible to the model.
  - Approval is always required for configurations that run programs, such as `data "external"` and `local-exec`.

## Install

Terrafy is a single Go binary. With Go 1.26 or later:

```sh
go install github.com/SomnaiseResearch/terrafy/cmd/terrafy@latest
```

Or build from a clone:

```sh
git clone https://github.com/SomnaiseResearch/terrafy
cd terra
go build -o terrafy ./cmd/terrafy
```

Terrafy needs `terraform` or `tofu` on the PATH. Some features need newer versions: import blocks need Terraform 1.5 and `terraform test` needs 1.6. The following are optional:

- Docker for the sandbox;
- `trivy`, `checkov`, `kics` and `tflint` for more scanners;
- the `aws`, `az` and `gcloud` CLIs for cloud context;
- `terragrunt` for Terragrunt units, `infracost` (with an API key) for plan costs.

`terrafy doctor` shows what it found.

## Quick start

```sh
cd my-infrastructure
terrafy
```

The first time, Terrafy asks whether you trust the folder, and when no model is set up it lets you pick a provider, paste its API key and choose a model, all inside the interface (the key is saved in `~/.terrafy/credentials.toml`, readable only by you and protected from the agent). A key in the environment (`ANTHROPIC_API_KEY`, `DEEPSEEK_API_KEY`, ...) works as well. Terrafy takes the whole terminal: the conversation above, the input at the bottom, the permission mode below it. `shift+tab` cycles the modes (normal, accept edits, plan, auto), as do `/normal`, `/accept-edits`, `/plan-mode` and `/auto`.

Then describe what you want:

> Create a private S3 bucket for application logs in eu-central-1 with a 90 day expiry, and prove that it deploys in the sandbox.

Terrafy explores the workspace and reads the schemas it needs. It writes the code, validates and scans it, and applies it to the local emulator. Then it reports what it verified.

For one prompt, scripts or CI:

```sh
terrafy -p "Add a CloudWatch alarm for 5xx errors on the load balancer in modules/web" --mode accept-edits
terrafy -m deepseek/deepseek-flash -p "Explain what this module creates" --output-format json
terrafy -c                          # continue the last session in this project
```

The exit code is 0 when the task is done, 1 on an error, and 2 when the run ended without finishing: a `--goal` the check did not confirm, `max_turns` reached, an interrupt or a refusal.

Inside the interface, type `/` for commands:

| Command | What it does |
|---|---|
| `/model` | Show or switch the model |
| `/effort` | Set the reasoning effort |
| `/mode` | Set the permission mode (shift+tab cycles) |
| `/target` | Choose where changes may be applied |
| `/plan`, `/validate`, `/scan`, `/check`, `/map` | Run Terraform tools directly |
| `/sandbox` | Show, start or stop the local emulator |
| `/goal` | Keep working until an independent check confirms a goal |
| `/graph` | Show the resources of a module as a dependency tree |
| `/undo` | Revert the files changed in the last turn |
| `/init` | Write `AGENTS.md`, the project guide for agents |
| `/cost` | Show tokens and cost of the session |
| `/help` | List everything else |

## Where changes go

Terrafy never runs `terraform apply` against a real account unless you ask for it.

| Target | Real applies | Sandbox applies | Use it for |
|---|---|---|---|
| `sandbox` (default) | never | yes, to the local emulator | Writing and testing code |
| `cloud` | yes, with a plan from the same session and a typed confirmation for every apply | yes | Operating real infrastructure |
| `none` | never | never | Review and planning only |

Set the target with `--target`, `/target` or `target = "cloud"` in your user configuration. The project file of an untrusted project cannot unlock `cloud`. Through the shell, `terraform apply` and `destroy` are refused unless the target is `cloud`, and even then they always ask first.

The **permission mode** decides how often Terrafy asks:

| Mode | Behavior |
|---|---|
| `default` | Asks before file edits and before commands that change things |
| `accept-edits` | Edits files without asking; still asks for commands |
| `plan` | Read only: it investigates and proposes, nothing is changed |
| `auto` | Runs normal actions without asking; dangerous ones still ask |

## Use it without a model

The Terraform tools also work as plain commands. They are useful in CI:

```sh
terrafy check modules/network                 # schema, validate, lint, policies, scanners; exit 2 on blocking findings
terrafy scan --format sarif > terrafy.sarif   # for GitHub code scanning
terrafy scan --profile cis --fail-on medium   # stricter audit
terrafy policy --profile cis                  # only the Rego policy pack
terrafy plan modules/app                      # plan with blast radius and moved block hints; offline against a local state without credentials
terrafy plan --from plan.json                 # blast radius of an existing plan
terrafy graph modules/network                 # dependency tree of a module
terrafy graph modules/network --format mermaid  # the same as a Mermaid flowchart for docs and pull requests
terrafy import discover --types aws_s3_bucket,aws_dynamodb_table --out imports.tf   # import blocks for existing objects
terrafy import discover --cloud azure --resource-group rg-web --out imports.tf       # an Azure resource group
terrafy import discover --cloud gcp --project acme-prod --types google_storage_bucket # a Google Cloud project
terrafy init                                  # write AGENTS.md for this repository (uses a model)
terrafy review --base origin/main             # gate the modules this branch changed, Markdown summary
terrafy schema aws_s3_bucket_lifecycle_configuration
terrafy docs azurerm_key_vault --section arguments
terrafy sandbox up                            # start the local AWS emulator and print its environment
terrafy skills                                # list skills
terrafy mcp                                   # connect to configured MCP servers and list their tools
```

In GitHub Actions, the bundled action runs the scan and uploads SARIF to code scanning:

```yaml
- uses: SomnaiseResearch/terrafy@v0.1.0
  with:
    path: infra
    profile: cis
    fail-on: high
    review: true   # on pull requests: gate the changed modules and comment a summary
```

`terrafy review` does the same locally: it finds the modules a branch changed, runs the full quality gate on them (schema, validate, an offline plan with mocked providers, structure, policies, scanners) and prints a Markdown summary; `--post` adds it to the pull request.

With [pre-commit](https://pre-commit.com), add the `terrafy-check` or `terrafy-scan` hook from this repository. The Docker image bundles Terrafy with OpenTofu, TFLint and Trivy.

## Security checks

The policy pack has two profiles. `baseline` is the default and covers open SSH and RDP, unencrypted databases, public buckets, wildcard IAM and TLS minimums. `cis` adds the CIS controls that are a matter of policy. Rules that implement a CIS control name it, with a benchmark version pinned per provider. Two independent sources confirmed the numbering of each pinned version. See [docs/policies.md](docs/policies.md) for the rules, their sources and how to write your own.

When a rule conflicts with something you asked for, Terrafy keeps your requirement and documents the exception. For example, a website bucket must be public:

```hcl
# terrafy:ignore:TFY-AWS-007 static website bucket, public by design
resource "aws_s3_bucket" "site" {
  bucket = "www.example.com"
}
```

## The sandbox

`sandbox_apply` copies the module and points every AWS endpoint at a local emulator. It applies the copy with an empty environment that contains no real credentials. Then it runs your verification commands (for example `aws s3api get-bucket-encryption`) and destroys everything. Overrides pin the account ID, so a misconfigured endpoint fails instead of reaching a real account.

| Engine | Image | Notes |
|---|---|---|
| `aws-emulator` | built from AWS's published package | Official AWS Emulator (CC0). Open Terraform gaps: `aws_s3_bucket` with hashicorp/aws 6.23.0 or later, `aws_security_group` egress |
| `floci` | `floci/floci` | MIT |
| `moto` | `motoserver/moto` | Apache-2.0 |
| `localstack` | `localstack/localstack` | Needs `LOCALSTACK_AUTH_TOKEN` |

The automatic engine choice is Floci: it applied, verified and destroyed every AWS result of the evaluation. The official AWS Emulator is available with `engine = "aws-emulator"`; it cannot yet create S3 buckets with hashicorp/aws 6.23 or later (they need the S3 Control tag API).

Azure and Google Cloud have no comparable emulators. For them, Terrafy relies on `terraform test` with mock providers, on plans and on the policy checks.

With `deploy = "note"` or `"block"` in the `[gate]` section of your own configuration, the quality gate deploys changed AWS root modules this way by itself once every other stage passed, and caches the result per content. It finds what only an apply shows; a FIFO queue whose name lacks `.fifo`, for example, passes validate, the mocked plan and every scanner and fails here. Configurations that run local programs are never deployed automatically.

## Extend it

- **Skills** are Markdown playbooks that the agent loads when a task matches. It has 18 built in, for example `aws-s3-secure`, `state-refactoring`, `import-existing`, `provider-upgrade` and `drift-remediation`. Add your own in `~/.terrafy/skills/<name>/SKILL.md` or, for a trusted project, in `.terrafy/skills`.
- **Slash commands** are prompt templates in `~/.terrafy/commands/<name>.md` or `.terrafy/commands`. They support `$ARGUMENTS` and `$1` to `$9`.
- **Hooks** use the Claude Code format (`PreToolUse`, `PostToolUse`, `UserPromptSubmit`, `Stop`, `SessionStart`). Exit code 2 blocks an action.
- **MCP servers** come from your configuration:

  ```toml
  [mcp_servers.terraform]
  command = "docker"
  args = ["run", "-i", "--rm", "hashicorp/terraform-mcp-server"]
  ```

- **Policies** are your own Rego rules in `~/.terrafy/policies`.
- **Project instructions** are read from `TERRAFY.md`, `AGENTS.md` or `CLAUDE.md` in the project.

## Configuration

Settings are read in layers. Later layers win:

1. built-in defaults;
2. `~/.terrafy/config.toml`;
3. `.terrafy/config.toml`, then `.terrafy/config.local.toml`;
4. `TERRAFY_*` environment variables;
5. flags.

```toml
model  = "anthropic/claude-opus-5-5"
effort = "high"
target = "sandbox"

[permissions]
mode  = "default"
allow = ["bash(terraform plan*)", "tf_plan"]

[gate]
fail_on = "high"

[policy]
profile = "baseline"

[cloud.aws]
profile = "readonly"
region  = "eu-central-1"
```

Project files can execute code or redirect credentials through hooks, MCP servers, providers and allow rules. Terrafy therefore applies them only after you trust the project with `terrafy config trust` or `--trust`. Until then, a project file can only make Terrafy stricter. See [docs/configuration.md](docs/configuration.md) for every setting.

## Evaluation

`terrafy eval` measures the agent on Terraform tasks for AWS, Azure and Google Cloud and compares it with a general coding agent that uses the same model and harness without the Terraform engine. The tasks range from secure greenfield builds and requests that say nothing about security to refactors with `moved` blocks, imports, provider upgrades, `terraform test` suites, large multi-service platforms and repositories with several modules and environments. Each run is checked stage by stage on a fresh copy: syntax, `terraform validate`, intent checks written in Rego, high security findings and, where asked, `terraform test`.

Latest results with DeepSeek Flash (details in [evals/results](evals/results/README.md)):

| | Terrafy | Same model as a generic agent |
|---|---|---|
| All 32 tasks pass every check | 32/32 | 31/32 |
| Web server runs on AWS, Azure and Google Cloud that keep SSH closed to the internet (all rounds) | 38/38 | 10/32 |
| Refactor runs of existing infrastructure that keep every object (state tasks, all rounds) | 84/84 | 72/84 |
| Results that deploy in the AWS emulator | 14/14 | 15/15 |
| Five judgment tasks at low reasoning effort | 10/10 | 5/10 |
| All tasks at low reasoning effort (rounds 15, 17, 21, 25 and 29) | 193/193 | 168/193 |

A strong model already writes valid Terraform; the difference is what nobody spells out: SSH that should not be open, objects a refactor must not destroy, secrets that must not be in code.

Three checks use the local sandbox. `--deploy` applies every AWS result and destroys it again. State tasks start from real state: the harness deploys their start files once, gives every run the resulting `terraform.tfstate`, and then plans each result against it, so every object a refactor would destroy, replace or drop from the state fails the run. Emulator tasks start from objects that exist but are not managed by Terraform, and plan each result against them: an import must adopt them without changes. Every report also lists the failed tool calls of each variant. See `evals/tasks`, `internal/eval` and the results in `evals/results`.

## Status

Terrafy is young. Everything described here is implemented and covered by tests, and the agent loop has been exercised end to end with DeepSeek models. Expect rough edges, and read every plan before you apply it.

## Contributing and security

See [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup. Please report vulnerabilities as described in [SECURITY.md](SECURITY.md).

## License

Apache License 2.0, see [LICENSE](LICENSE).
