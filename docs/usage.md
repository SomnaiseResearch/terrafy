# Using Terrafy

## Install

Terrafy is a single binary. On macOS and Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/SomnaiseResearch/terrafy/main/scripts/install.sh | sh
```

The script picks the archive of the latest release for your system, checks it against the release's `checksums.txt` and installs `terrafy` to `/usr/local/bin` when that is writable, otherwise to `~/.local/bin`. `TERRAFY_VERSION=v0.2.0` installs a given release and `TERRAFY_INSTALL_DIR` another directory. Windows archives and all checksums are on the [releases page](https://github.com/SomnaiseResearch/terrafy/releases).

With Go 1.26 or later:

```sh
go install github.com/SomnaiseResearch/terrafy/cmd/terrafy@latest
```

Or build from a clone:

```sh
git clone https://github.com/SomnaiseResearch/terrafy
cd terrafy
go build -o terrafy ./cmd/terrafy
```

Terrafy needs `terraform` or `tofu` on the PATH. Some features need newer versions: import blocks need Terraform 1.5 and `terraform test` needs 1.6. The following are optional:

- Docker for the sandbox;
- `trivy`, `checkov`, `kics` and `tflint` for more scanners;
- the `aws`, `az` and `gcloud` CLIs for cloud context;
- `terragrunt` for Terragrunt units, `infracost` (with an API key) for plan costs.

`terrafy doctor` shows what it found.

### Updating

`terrafy update` replaces the running binary with the latest release. It downloads the archive for this platform, checks it against the release's `checksums.txt`, runs the new binary to make sure it starts and reports the expected version, and only then moves it into place in one rename; on any problem nothing changes. `--version v0.4.0` installs a given release (`--force` to go back to an older one), and `--check` only says whether a newer release exists, with exit status 2 when one does. A binary that Homebrew, Nix or Scoop manages is left to its package manager. Provider upgrades are `terrafy upgrade`.

In the interface, `/update` does the same without leaving it; the new version runs from the next start. When a release build starts the interface, it asks GitHub at most once a day whether a newer release is out and says so under the header. Builds from source never ask, and `TERRAFY_NO_UPDATE_CHECK=1` turns it off.

## Quick start

```sh
cd my-infrastructure
terrafy
```

The first time, Terrafy asks whether you trust the folder and which model to work with. There is no default model: it lists every model your keys and running local servers (Ollama, LM Studio, vLLM) offer, and you choose; without any key it lets you pick a provider, paste its API key and choose a model, all inside the interface (the key is saved in `~/.terrafy/credentials.toml`, readable only by you and protected from the agent). A key in the environment (`ANTHROPIC_API_KEY`, `DEEPSEEK_API_KEY`, ...) works as well. Terrafy takes the whole terminal: the conversation above, the input at the bottom, the permission mode below it. `shift+tab` cycles the modes (normal, accept edits, plan, auto), as do `/normal`, `/accept-edits`, `/plan-mode` and `/auto`.

Then describe what you want:

> Create a private S3 bucket for application logs in eu-central-1 with a 90 day expiry, and prove that it deploys in the sandbox.

Terrafy explores the workspace and reads the schemas it needs. It writes the code, validates and scans it, and applies it to the local emulator. Then it reports what it verified.

`@path` in a prompt attaches a file: text files up to 200 kB come inline, and images (PNG, JPEG, GIF or WebP up to 5 MB) go to the model as images. So an architecture diagram, a whiteboard photo or a console screenshot can be the starting point:

> Write the Terraform for @docs/architecture.png as one root module, with security groups that only allow the arrows in the diagram.

Claude, GPT, Gemini and DeepSeek V4.1 Flash read images. When a model refuses one, Terrafy takes it out of the conversation and says so, and `/model` picks one that reads images. `@` works the same in `terrafy -p`, and the agent opens images in the project by itself: "implement docs/architecture.png" needs no `@`.

For one prompt, scripts or CI:

```sh
terrafy -p "Add a CloudWatch alarm for 5xx errors on the load balancer in modules/web" --mode accept-edits
terrafy -m deepseek/deepseek-flash -p "Explain what this module creates" --output-format json
terrafy -c                          # continue the last session in this project
```

The exit code is 0 when the task is done, 1 on an error, and 2 when the run ended without finishing: a `--goal` the check did not confirm, `max_turns` reached, an interrupt or a refusal.

Inside the interface, type `/` for commands. The menu lists the commands that match what you typed; up and down choose, tab completes, enter runs. A command that takes a value opens a list of the values when you give none, each with what it does, the current one marked; `/effort high` sets it directly. Both ways check the value and save it in `~/.terrafy/config.toml`, except the permission mode and the cloud target, which hold for the session.

| Command | What it does |
|---|---|
| `/model` | Choose the model: the models of the providers that have a key, or any `provider/model` |
| `/settings` | Every setting by section (model, API keys, permissions, quality gate, context, interface, sandbox, cloud); type to search |
| `/effort` | Choose the reasoning effort; the list shows the levels the model accepts |
| `/mode` | Choose the permission mode (shift+tab cycles) |
| `/target` | Choose where changes may be applied |
| `/cloud` | Choose the main cloud to build for when a request names none |
| `/pr` | Open a pull request for the work of the session: branch, commit, push and a description with the blast radius and the gate result |
| `/review` | Check the Terraform this branch changes against its base, as `terrafy review` does |
| `/checks` | Read the failing checks of the branch's pull request, with their logs, and fix them |
| `/issue` | Work on a GitHub issue and offer a pull request that closes it |
| `/ci` | Set up GitHub Actions: checks and plans on pull requests, gated applies with OIDC, actions pinned to commit SHAs |
| `/shells` | The commands the agent runs in the background: `/shells` lists them, `/shells <id>` shows the output, `/shells stop <id>` stops one |
| `/test` | Write `terraform test` files for a module that only plan against mock providers, then check with mutants (a CIDR opened, encryption turned off, a validation removed) that they catch real mistakes |
| `/upgrade` | Upgrade a provider (`/upgrade aws 6`): the report of what breaks, then the constraint, the lock file and the fixes, checked by the gate |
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
| `normal` | Asks before file edits and before commands that change things (`default` works too) |
| `accept-edits` | Edits files without asking; still asks for commands |
| `plan` | Read only: it investigates and proposes, nothing is changed |
| `auto` | Runs normal actions without asking; dangerous ones still ask |

## Terrafy in pull requests and issues

With the agent action, Terrafy answers a comment on GitHub. Someone with write access writes `@terrafy` and the task, for example `@terrafy fix the failing checks` on a pull request or `@terrafy add a lifecycle rule for the logs bucket` on an issue. Terrafy works on the branch in CI, checks its changes with the quality gate, pushes them to the pull request (on an issue: to a new branch with a pull request that closes it) and replies with what it changed and checked.

Copy [docs/examples/terrafy-agent.yml](examples/terrafy-agent.yml) to `.github/workflows/` and put the model provider's key in a repository secret. The action:

- runs only for comments by the repository's owners, members and collaborators, so nobody else spends the key;
- never works on a pull request from a fork, whose code would run next to the key, and says so in a comment;
- passes the comment to Terrafy through the environment, never through a shell line;
- commits the changes but never state files, plans or `.terraform`, and pushes only to the pull request's branch;
- runs Terrafy with the `none` target, so nothing is applied anywhere.

## Use it from another agent

`terrafy mcp serve` runs an MCP server on standard input and output. Another coding agent then gets Terrafy's checks while its own model writes the Terraform: `tf_schema` (the exact schema of the locked provider version), `tf_docs`, `tf_registry`, `tf_map`, `tf_validate`, `tf_check` (the full quality gate), `tf_plan` (a plan with its blast radius, offline against a local state without credentials), `scan` and `aws_iam_actions`.

```sh
claude mcp add terrafy -- terrafy mcp serve        # Claude Code
```

```json
{"mcpServers": {"terrafy": {"command": "terrafy", "args": ["mcp", "serve"]}}}
```

The JSON is for Cursor (`.cursor/mcp.json`); Codex takes `[mcp_servers.terrafy]` with `command = "terrafy"` and `args = ["mcp", "serve"]` in `~/.codex/config.toml`.

Real applies, state changes and `terraform test` are never offered. `--sandbox` adds deployments to the local AWS emulator, `--cloud` read-only lookups in your accounts and import discovery. Terrafy's own checks still apply to every call: nothing outside the project, nothing its permission rules would only allow after asking the user.

## Drift

`terrafy drift` runs a refresh-only plan in every root module (or the directories you name) and reports each object that changed outside Terraform: what changed, how risky it is and what the next apply would do to it. Planning needs read access to the cloud account; nothing is changed. It exits with 0 when there is no drift, 2 when there is, and 1 on an error.

```sh
terrafy drift                       # every root module of the workspace
terrafy drift envs/prod --json      # one module, as JSON
terrafy drift --issue               # keep a GitHub issue labelled drift up to date
```

For every drifted object, `terrafy drift` reads who changed it last outside Terraform from the cloud's audit log, read-only through the `aws`, `az` and `gcloud` CLIs: AWS CloudTrail (`cloudtrail:LookupEvents`, 90 days), the Azure Activity Log (90 days) or Google Cloud's Admin Activity audit logs. The report names the principal, the operation, the time and the client, such as `arn:aws:sts::123456789012:assumed-role/Admin/alice via console, AuthorizeSecurityGroupIngress on 2026-12-15 14:02 UTC`; Terraform's own changes are recognized by their user agent and skipped. `--who=false` leaves this out. The agent asks the same logs with `cloud_context` and op=history.

With `--issue`, one open issue labelled `drift` carries the report: opened when drift appears, updated while it stays, closed when everything matches the code again. [docs/examples/terrafy-drift.yml](examples/terrafy-drift.yml) runs this every morning with a read-only role through OIDC. Comment `@terrafy adopt this drift into the code` on the issue, with the agent workflow, to get a pull request that adopts it.

## Models

```sh
terrafy models              # every model your keys and local servers offer
terrafy models openrouter   # one provider
terrafy models --json
```

Terrafy has no default model. Any model that can call tools works, from every built-in provider (see [configuration](configuration.md)) and from any endpoint that speaks the OpenAI or Anthropic protocol. `terrafy models` asks each provider with a key and each local server that runs for its chat models, with context window and price where the provider says, and leaves out embedding, speech and image models and the ones the provider marks as unable to call tools. Choose with `--model provider/model`, `/model` in the interface, or `model` in the configuration.
## See what a change does, without credentials

`terrafy diff [dir] --base origin/main` is a virtual plan: it applies the root module as the base has it with mocked providers into a test state, then plans the working tree against that state. It needs no credentials, no state and no cloud, and works for every provider; Terraform 1.11 or later runs it.

```
Plan: 1 to add, 1 to change, 1 to destroy; 1 moved.
  - aws_sqs_queue.orders_dlq
      note: removed from configuration; if it was renamed, add a moved block, to stop managing it use a removed block
  ~ module.orders.aws_sqs_queue.this (moved from aws_sqs_queue.orders)
      redrive_policy: (computed) → (known after apply)
  + module.orders.aws_sqs_queue.dlq

If a destroyed object and a new one are the same object, a moved block keeps it:
  moved {
    from = aws_sqs_queue.orders_dlq
    to   = module.orders.aws_sqs_queue.dlq
  }
```

A refactor that changes nothing shows only moves. Everything else shows with the arguments it changes: a policy statement, a tag a module no longer sets, a reference that now points at another object (mock values name their object, so `endpoint: (aws_sqs_queue.jobs.arn) → (aws_sqs_queue.worker.arn)`), objects a `removed` block lets go, data sources read with other arguments and changed outputs. A destroy of an object whose `prevent_destroy` went away with its block is flagged as critical. Variables come from `terraform.tfvars` and `*.auto.tfvars` of each version, and `--var-file` adds more; required variables without a value get placeholders. Import blocks are left out, since a mocked provider cannot import.

`--base HEAD` shows uncommitted changes, `--json` prints the result as data. It exits with 0 when the change only moves objects or removes them from the state, 2 when it changes infrastructure, and 1 when Terraform could not plan it. The agent calls the same check as `tf_diff` to prove its refactors, and other agents get it through `terrafy mcp serve`. For AWS, the real provider then plans the change offline against the same state (no credentials; data sources keep their mocked values), so an update it would replace shows as a replacement with the argument that forces it, such as a new bucket name. For other providers, and for what a provider normalizes, a real plan or `terrafy rehearse` shows that.

## Pin what a module depends on

A root module that follows a git tag or branch, or a range of registry versions, can get other code on the next `terraform init`: a tag can be moved, and the lock file locks providers, not modules. After the HCP Terraform incident of December 2026, HashiCorp advised pinning dependencies ([HCSEC-2026-64](https://discuss.hashicorp.com/t/78844)). `terrafy pin` resolves each git ref to its commit (`git ls-remote`) and each registry range to the version `init` installed (while the call still names that module and the version meets the range), or else the newest one that matches, and writes them into the module calls:

```hcl
module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "5.21.0" # was versions ~> 5.0
}

module "label" {
  source = "git::https://github.com/cloudposse/terraform-null-label.git?ref=488ab91e34a24a86957e397d9f7262ec5925586a" # was ref 0.25.0
}
```

A git source with `depth` (a shallow clone) loses that parameter when it is pinned, and so does one that already has a commit and `depth`: a shallow clone takes a branch or tag name, so `terraform init` fails on a commit with it. Subdirectories and the other parameters stay. Child modules keep their ranges, since their callers decide. It also lists lock files whose providers have checksums for this platform only (installed from a cache or a mirror), on which `terraform init` fails elsewhere, with the `terraform providers lock` command that adds the other platforms. A lock file that cannot be read or parsed, or whose `hashes` hold something other than checksums (a number, a null, a string without a scheme such as `h1:`), is named with the line of each problem and never passes; `terraform init` rejects it too. `terrafy pin --check` changes nothing, for CI. It exits with 0 when every module source and lock file was checked and is pinned, 2 when something is not pinned or a lock file lacks platforms, and 1 when the check is incomplete: a module call whose git ref or registry range could not be resolved (git or the registry did not answer, or no version matches), or a lock file that cannot be checked. When both apply, it exits with 2, since `terrafy pin` can fix what it found; the output still says that the check is incomplete, and `--json` reports `"complete": false`. The quality gate notes root modules that follow a git tag.
## Leave something out of a plan

Terraform has `-target` but no way to plan everything except one part ([hashicorp/terraform#2253](https://github.com/hashicorp/terraform/issues/2253)). `terrafy plan --exclude module.legacy` and the agent's `tf_plan` with `exclude` do it: Terrafy reads Terraform's dependency graph (`terraform graph`) and the state, plans every other resource with `-target`, and leaves out what depends on an excluded resource as well, since a target would pull the excluded one back in. It names both:

```
Planned 41 of 47 resources with -target. Excluded: module.legacy.aws_instance.app, module.legacy.aws_eip.app.
Also left out because they depend on an excluded resource: aws_route53_record.app.
```

Exclusions name resources or modules and take globs (`aws_instance.*`, `module.*.aws_s3_bucket.logs`); `--target` takes globs too. Objects only the state has, whose configuration was removed, stay in the plan unless an exclusion names them. A targeted plan is partial, so plan everything before an apply.
`terrafy review` adds a virtual plan for every root module the branch changes, directly or through a module it calls (at most three by default, `--virtual-plans` changes that), and names the root modules that read a changed module's state through `terraform_remote_state` or `tfe_outputs`: a branch that removes an output they read blocks the review, and a changed value is pointed out.

## Split a big state

A root module with hundreds of resources plans slowly and makes every change risky; the guides advise splitting by how often things change and stateful against stateless. `terrafy split` moves resources and module calls (globs allowed) into a new root module:

```sh
terrafy split envs/prod --move aws_vpc.main --move 'aws_subnet.*' --to envs/network          # show the plan and the proof
terrafy split envs/prod --move module.db --to envs/db --state state.json --write             # write it
```

- The data sources, locals and variables the moved blocks use come along, with their values from `terraform.tfvars`.
- Values that cross between the two become outputs on one side and `terraform_remote_state` reads on the other; outputs that only read moved objects move along. A split where each side would read the other is refused with what crosses, since two states that read each other can never be applied one after the other.
- The old root gets `removed` blocks with `destroy = false` (Terraform 1.7 or later); the new one gets `import` blocks for every instance in the state, by resource identity where the provider records one (Terraform 1.12 or later; the AWS provider 6 does for many types), else by ID, and a backend with its own key.
- Then the split is proven in a scratch copy: both root modules validate, and with a state (the module's `terraform.tfstate`, or `terraform state pull` output with `--state`) the state is split in two and each half is planned offline, which must change nothing (AWS; nothing reaches a cloud).

Without `--write` nothing changes. The summary says which root to apply first: the one that writes the outputs the other reads. The agent uses the same through `tf_split`.

## Explain a plan

A plan lists what changes, not why. `terrafy explain plan.json --base origin/main` reads a plan (`terraform show -json tfplan`) and the branch's change, and groups the plan's changes by their cause: a resource block the branch changed, a variable or local value they use (also through other locals or a `.tfvars` file), the inputs of a module call, or a local module's source. What no part of the branch explains comes first: drift, a new provider default or an upstream module version.

```
## What causes the plan's 3 changes

**Not explained by this change: 1** (drift, a new provider default or an upstream module version; check these first)
- update `aws_iam_role.ci`

**`var.size` changed: 1**
- update `aws_instance.app[0]` (instance_type)
```

It exits with 2 when some changes are not explained, so a CI job can flag them; `--json` gives the causes as data. Without a plan, `terrafy explain --virtual envs/prod --base origin/main` explains a virtual plan of the branch: no credentials, state or plan file needed.

## Rehearse a change

A plan of a change shows what it does to its own state; it cannot show what it does to infrastructure the base version already deployed. `terrafy rehearse [dir] --base origin/main` applies the module as the base has it in the local AWS sandbox, then plans and applies the working tree on top of that state, plans once more and destroys everything:

```
Rehearsal on floci (account 000000000000) in 2m27s: the base applied, and the change applied on top.
What the change does to the deployed objects (1):
  - replace aws_sqs_queue.jobs (forced by name)
The plan after the change is empty: it converges.
```

It finds forced replacements, failures that only an apply shows and perpetual diffs before anything merges. It exits with 0 when the change applies and replaces or deletes nothing critical, 2 when it does or fails to apply, and 1 on an error. Like `sandbox_apply` it serves AWS modules only and never uses real accounts; GitHub's hosted runners have the Docker it needs.

## Secrets in the state

Marking a value sensitive hides it in plans and output; the state still holds it in plain text. `terrafy secrets [dir]` lists the sensitive values a state holds, without printing any of them, and says how the provider version in use lets each stay out:

```
terraform.tfstate holds 3 sensitive values in plain text:
  aws_db_instance.main  password
      keep it out: use the write-only argument password_wo, which Terraform never stores (Terraform 1.11 or later), with password_wo_version to change it
  output.db_password
      keep it out: root module outputs are stored in the state: read the value where it is needed instead of passing it through an output
  random_password.db  result
      keep it out: generate it with ephemeral "random_password", which is never stored (Terraform 1.10 or later)
```

After an incident at the state's host, the list is what to rotate. It reads the module's `terraform.tfstate`, or a file from `terraform state pull` with `--state`, and exits with 2 when the state holds secrets. The quality gate already notes such arguments in the code while the agent writes it.

## The role a pipeline needs

Pipelines that apply Terraform usually run with a role that is guessed and then widened until the apply works. `terrafy iam [dir]` records it instead: it applies a copy of the AWS root module in the local sandbox, plans it again and destroys it, with the AWS provider's request log on. Every request names its service and operation, and the AWS service reference names the actions that authorize each operation (`HeadBucket` is authorized by `s3:ListBucket`, `DeleteBucketCors` by `s3:PutBucketCORS`). The result is three policies:

- a read-only **plan role** for `terraform plan`;
- an **apply role** for `terraform apply`, with the plan's reads;
- a **destroy role** for `terraform destroy`, with the plan's reads.

```sh
terrafy iam envs/dev                  # print the three policies
terrafy iam envs/dev --out policies   # also write plan.json, apply.json and destroy.json
```

Resources are `"*"`: the log names operations, not the objects they touched, so scope them to the ARNs the module creates. The emulator answers like AWS for what it implements; a real account can need more (KMS for encrypted resources, `iam:PassRole` for roles a service assumes), so test the role once there. No real account is used. The agent gets the same result from `sandbox_apply` with `iam: true`.

## Provider upgrades

`terrafy upgrade <provider> [dir]` shows what moving a module to another provider version breaks, before anything changes. It checks the code against the schema of the version the module uses and of the target version, and lists what only the target reports: resource types and arguments it removed, arguments it now requires or computes itself, and deprecations, with the provider's upgrade guide from the registry. The target version is loaded in a scratch directory; the module and its lock file stay as they are. It exits with 0 when the code needs no change, 2 when it must change, and 1 on an error.

```sh
terrafy upgrade aws --to 6                 # the newest 6.x
terrafy upgrade hashicorp/tls modules/pki  # the newest version
terrafy upgrade google --to 6.2 --json     # the newest 6.2.x, as JSON
```

`--to` takes `latest` (the default), a major version (`6`), a minor version (`6.2`), an exact version (`6.2.1`) or a constraint (`"~> 6.0"`). Inside the interface, `/upgrade aws 6` has the agent do the whole upgrade with this list; the agent can also call the check as `tf_upgrade`, and so can other agents through `terrafy mcp serve`. A new major version can change behavior that no schema shows, such as defaults, so read the guide and review the plan.

## Use it without a model

The Terraform tools also work as plain commands. They are useful in CI:

```sh
terrafy check modules/network                 # schema, validate, lint, policies, scanners; exit 2 on blocking findings
terrafy scan --format sarif > terrafy.sarif   # for GitHub code scanning
terrafy scan --profile cis --fail-on medium   # stricter audit
terrafy policy --profile cis                  # only the Rego policy pack
terrafy plan modules/app                      # plan with blast radius and moved block hints; offline against a local state without credentials
terrafy plan --from plan.json                 # blast radius of an existing plan
terrafy pin --check                           # module sources on a tag or a version range, lock files for one platform; exit 2, 1 if incomplete
terrafy plan envs/prod --exclude module.legacy  # everything else, with -target; what depends on module.legacy is left out and named
terrafy plan --target 'module.*.aws_s3_bucket.logs'  # globs in targets
terrafy iam envs/dev --out policies           # plan, apply and destroy roles recorded in the sandbox
terrafy split envs/prod --move module.db --to envs/db   # split a state, proven to change nothing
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
- uses: SomnaiseResearch/terrafy@v0.5.0
  with:
    path: infra
    profile: cis
    fail-on: high
    review: true   # on pull requests: gate the changed modules and comment a summary
```

`terrafy review` does the same locally: it finds the modules a branch changed (their `.tf` files, variable files, lock file or tests), runs the full quality gate on them (schema, validate, an offline plan with mocked providers, structure, policies, scanners) and prints a Markdown summary; `--post` adds it to the pull request. For a module whose interface the branch changes, it compares the variables, outputs and `moved` blocks with the base and checks every module in the repository that calls it: a caller that sets a removed variable, misses a new required one or reads a removed output blocks the review, with its file and line.

### Exit codes in CI

`scan`, `check` and `review` exit with 0, 1 or 2, and a CI job fails on anything but 0:

| Command | 0 | 2 | 1 |
|---|---|---|---|
| `terrafy scan` | The scan ran and no finding reached `--fail-on`. Without `--fail-on`, findings never fail the command; a scanner that fails while others run is a warning. | A finding has at least the `--fail-on` severity | An error: an invalid flag, a missing directory, no scanner that could run |
| `terrafy check` | The quality gate passed; notes and suggestions do not fail it | Something must be fixed, including an existing object the change would destroy or replace (compared with a local `terraform.tfstate` or the last commit) | An error: a directory without Terraform files, for example |
| `terrafy review` | Nothing blocks; suggestions and existing objects the branch would destroy or replace are warnings in the summary | A gate finding that must be fixed, a caller in the repository that would fail, a removed output another root module reads, or with `--fail-on-destroy` a destroy or replacement of an existing object | An error: not a git repository, an unknown `--base`, a failed `--post` |

So pass `--fail-on` to `terrafy scan` in CI: without it, a scan with high findings still passes. The bundled action passes `--fail-on high` unless its `fail-on` input says otherwise, and with `review: true` it fails the job when the review blocks; its `fail-on-destroy: true` passes `--fail-on-destroy` to the review.

With [pre-commit](https://pre-commit.com), add the `terrafy-check` or `terrafy-scan` hook from this repository. The Docker image bundles Terrafy with OpenTofu, TFLint and Trivy.
