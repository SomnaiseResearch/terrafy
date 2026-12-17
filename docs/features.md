# Features

## Why another coding agent

General coding agents write Terraform from memory, and memory is the problem. Provider schemas change with every release. Studies of model-written Terraform found that:

- 94.5% of technical failures were schema errors such as arguments that do not exist [[F1]](https://arxiv.org/abs/2512.14792);
- about 90% of generated configurations pass `terraform validate` whether or not they do what was asked [[B5]](https://arxiv.org/abs/2604.02382);
- generated infrastructure code had 3.2 to 3.9 times the vulnerability density of human templates [[B7]](https://arxiv.org/abs/2608.28021).

Repair loops add problems of their own. Some fixes only silence the scanner [[S13]](https://arxiv.org/abs/2606.26590), and some add new security regressions [[S15]](https://arxiv.org/abs/2608.13404).

Terrafy is built around these findings. It is a complete coding agent with files, shell, web, sub-agents, MCP, hooks and skills. Its tools, prompts and guard rails are designed for Terraform and OpenTofu.

## What it does

- **The Terraform your project needs.** When the installed Terraform does not meet the project's `.terraform-version` or `required_version`, or there is none, Terrafy fetches the newest release that fits (signature verified) and uses it, so validate and plan work in an old repository without tfenv.
- **Grounded in your provider version.**
  - `tf_schema` reads the exact schema of the provider version in your lock file.
  - Every file Terrafy writes is checked against that schema before `terraform validate` runs, with "did you mean" suggestions.
  - `tf_docs` fetches the registry documentation for the same version.
- **A quality gate before every answer.** When a turn changed `.tf` files, Terrafy checks them with:
  - the provider schema and `terraform validate`;
  - a destroy check: objects the change would destroy or replace, compared with the local state, the last commit or the start of the turn, with the `moved` blocks to add;
  - a state check before every plan: a local `terraform.tfstate` older than its backup, from another history (lineage), or older than a serial Terrafy saw before is reported before anything else and shown in the approval of a real apply, since a plan against an older state destroys or recreates what was deployed since;
  - secrets in state: a sensitive argument whose provider offers a write-only twin (`password_wo`), a data source or a generator (`random_password`) that also exists as an ephemeral resource. Marking a value sensitive only hides it in the output; these are found in the exact provider schema and keep the secret out of the state;
  - structure checks: version pins, typed and documented variables and outputs, no providers in child modules, naming;
  - an offline plan with mocked providers, which needs no credentials and works for every cloud. For a module that existed when the turn began it is a virtual plan against the module as the turn found it: the agent hears what its change does to existing objects (updates with their arguments, replacements the AWS provider forces, destroys of protected objects), and a change that only moves objects passes as a proven refactor;
  - the root modules that read a changed root module's state through `terraform_remote_state` or `tfe_outputs`: an output they use that the change removes blocks, and a new output they read comes with the order to apply them in;
  - the root modules that use a changed module, validated and planned the same way: a change to `modules/vpc` shows what it does in every environment that calls it, an output removed that one of them reads blocks there, and an object the change would replace or destroy in an environment with a local state blocks there too;
  - the team's standards from `[standards]`: required tags on every resource that takes them (default tags count) and allowed regions, blocking;
  - the IAM wiring of the workloads the turn touched, simulated offline: a role handed to a service (Lambda, ECS tasks, Step Functions, EC2 instance profiles, CodeBuild, EKS and others) whose trust policy does not let that service assume it blocks; permissions a workload needs and its role lacks are reported (reading a queue, stream or table stream a function is mapped to, with the queue's KMS key; a function's VPC network interfaces, dead-letter queue and logs; an ECS task's image pulls, awslogs logs and injected secrets);
  - the built-in policy pack, TFLint and Trivy (Checkov and KICS on request);
  - optionally a deployment of AWS root modules in the local sandbox, applied and destroyed again (`gate.deploy`).

  The interface shows the stages live. Terrafy keeps working until blocking findings are fixed, for at most three rounds by default, and says so when findings remain. Files written by shell commands, sub-agents and MCP tools are checked too, and a file that failed a check is checked again until it passes.
- **Security that serves the goal.**
  - 56 Rego policies run in process. 42 of them implement a CIS Foundations Benchmark control; the others catch configurations the cloud rejects at apply time (an S3 ACL on a bucket that disables ACLs), secrets or credentials written into the code, roles anyone can assume, authoritative IAM resources that remove grants made elsewhere, container images without a fixed version, and databases a destroy would delete without a trace. Trivy, Checkov, KICS and TFLint join when installed, and their findings are merged.
  - IAM action names are checked against the AWS service reference, so an invented action such as `s3:DeleteBucketOwnershipControls` (an API operation; the action is `s3:PutBucketOwnershipControls`) is caught before it fails with AccessDenied. `aws_iam_actions` looks actions up while the agent writes the policy.
  - Functional errors come first and high findings block. Medium and low findings are suggestions.
  - Conflicts with explicit requirements get a suppression with a reason, not a silent "fix". Secrets in code are the exception: they cannot be suppressed.
  - Scanner ratings that would bend the design are calibrated, such as open egress, which Trivy rates critical.
- **Honest fixes.** Suppressions need a reason, and findings that appear after a fix are flagged as possible regressions.
- **Workspaces.** In a root module with several CLI workspaces, `tf_plan` and `tf_state` take the workspace to use (through `TF_WORKSPACE`, so the selected one stays), every plan names the workspace it planned, and `tf_apply` applies a plan in the workspace it was made for. Without `var_files`, a plan of a workspace uses the variable file named after it (`prod.tfvars` in the module or in `env/`, `envs/`, `environments/`, `vars/`, `tfvars/` or `config/`) and says so.
- **Plans you can read.** `tf_plan` saves the plan and computes a rule-based blast radius:
  - deletes, and replacements with the attributes that force them;
  - changes to IAM, network and data resources;
  - exact `moved` blocks for renames and count to for_each switches;
  - drift rated by what the next apply would undo;
  - the monthly cost change when [Infracost](https://www.infracost.io) is installed.

  `exclude` plans everything except some resources or modules (globs allowed), with `-target` flags from Terraform's dependency graph: what depends on an excluded resource is left out too and named. Targets take globs.

  Without cloud credentials it plans offline against a local state file.
- **Secrets the state holds.** The agent's `tf_state` (op=secrets) and `terrafy secrets` list the sensitive values a state holds in plain text (never the values) with the write-only argument or ephemeral resource that keeps each out: the rotation list after an incident.
- **Deployment roles from a real apply.** `terrafy iam` and `sandbox_apply` with `iam: true` record the AWS provider's requests while the module is applied, planned again and destroyed in the sandbox, and write a read-only plan role, an apply role and a destroy role, with the actions the AWS service reference names for each operation.
- **Real deployments without a real cloud.** `sandbox_apply` applies a copy of the module to a local AWS emulator in Docker and runs your verification commands against it. Supported emulators are Floci (the default), the official AWS Emulator, moto and LocalStack. Real credentials are removed from the environment.
- **Web search without a key.** Parallel, Exa and Keenable are asked in turn, the way Hermes Agent does it, with a 20-minute cache; keys for Brave Search, Tavily or Exa raise the limits. Pages that block direct requests or need JavaScript are read through the same services.
- **Read-only cloud context.** `cloud_context` uses the aws, az and gcloud CLIs to look up identities, inventories and single resources, for references to existing infrastructure.
- **Imports at scale.** `import_discover` finds existing objects (AWS by resource type, an Azure resource group, a Google Cloud project) and writes import blocks for them; Terraform then generates the configuration, which Terrafy cleans until the plan shows only imports.
- **Memory.** When you correct the agent or state a convention (a tag every resource gets, a module layout, a folder it must not touch, how you want answers), it saves one sentence with its `memory` tool: in the project's `.terrafy/memory.md`, which the team shares when it is committed, or in yours across projects. Every later session starts with it. Entries that look like credentials are refused, and the file is plain Markdown to edit.
- **Conventions learned from the code.** Every session starts with what the project's code shows about its habits, so nobody has to explain them: the tag keys most resources carry and where they come from (`merge(local.tags, ...)`), the keys AWS `default_tags` add, how names start (`"${local.name_prefix}-"`), labels like `this` in child modules, the file layout, typed and documented variables, how provider and module versions are pinned, the state backend and its key pattern and locking, shared local and registry modules, `for_each` or `count`, and customer managed KMS keys. A habit needs three examples and a clear majority. The gate notes new resources that depart from it: tag keys the rest carries, a name that does not start like the others.
- **Recorded decisions.** Architecture decision records in `docs/adr`, `docs/decisions`, `adr` and the like are listed in every session with their titles, and the agent reads the ones a change concerns before making it.
- **Self-managed context.** After each turn the model sees a meter line. It prunes and summarizes its own history with a `context` tool; whatever it removes is archived and can be recalled by id, and emergency compaction is the fallback.
- **Goals.** `/goal <what must be true>` or `--goal` keeps Terrafy working across turns until an independent check confirms the goal from evidence in the conversation, within a round budget; `goal_model` lets a second model do that check.
- **GitHub.** The `github` tool (through the `gh` CLI) reads the branch, pull requests with their checks and the logs of failed runs, and issues; it opens pull requests with exactly the files of the change, signed off when the repository has a DCO, and pins workflow actions to commit SHAs. Pushing, pull requests and comments ask in every mode; it never force pushes or pushes to the default branch. `/pr`, `/review`, `/checks`, `/issue` and `/ci` start the common tasks.
- **In pull requests.** The agent action lets people with write access call Terrafy with `@terrafy` in a comment; it works on the branch in CI, pushes the fix and replies. Never on forks, never an apply.
- **In other agents.** `terrafy mcp serve` offers the schema, the quality gate, offline plans with a blast radius and the policy pack to Claude Code, Cursor or Codex over MCP; real applies are never offered.
- **Diagrams to Terraform.** `@architecture.png` in a prompt shows the model the image: a diagram, a whiteboard photo or a console screenshot becomes code that goes through the same gate as any other change. Works in the interface and with `terrafy -p`, and the agent opens a diagram in the project by itself when a task names it.
- **Expressions checked, not guessed.** The agent's `tf_eval` evaluates expressions in a module's context, offline, with variable values it chooses: what a nested `for` or `flatten` gives a `for_each`, which ranges `cidrsubnet` hands out, what a template renders. Providers are mocked, so values that need a resource's attributes show as known after apply.
- **Virtual plans.** `terrafy diff --base origin/main` and the agent's `tf_diff` show what a change does to every object of a root module without credentials, state or cloud, for every provider: the base version is applied with mocked providers into a test state, and the change is planned against it with Terraform's own evaluation, `moved` and `removed` blocks. A refactor shows only moves; every other change shows with the arguments it changes (policy documents by statement), and mock values name their object, so a reference that switches objects shows too. Objects a change destroys and creates again come with the `moved` block that keeps them, and a destroy of an object whose `prevent_destroy` went with its block is flagged. Policy documents in the root module are computed by the real AWS provider, offline, and for AWS the real provider also plans the change offline against the same state, so updates it would replace show as replacements with the argument that forces them. For other providers a real plan or `terrafy rehearse` shows replacements.
- **Plans explained.** `terrafy explain plan.json --base origin/main` groups a plan's changes by the part of the branch that causes them (a changed block, a variable or local they use, a module's inputs or source) and lists first what nothing in the branch explains: drift, new provider defaults, an upstream module. A reviewer reads a few causes instead of hundreds of changes. With `--virtual` it explains a virtual plan, so it needs no plan file and no credentials.
- **Mock data for tests.** `tf_mocks` writes `tests/mocks/<provider>/terrafy.tfmock.hcl` with plausible values for every attribute a module reads: the ARN of the right service (a role, a Lambda function, a queue, a key), valid policy JSON for `aws_iam_policy_document`, CIDR blocks, Cognito pool ids, EC2 ids, domain names and endpoints. With plain `mock_provider "aws" {}` a Lambda module's test fails on the random role ARN and policy JSON; pointed at this data with `source`, it passes. The gate's own mocked plans use the same ARNs, one per service, so they reject fewer valid configurations.
- **Search across a provider's documentation.** `tf_search` answers "which resource does that?" for the provider versions the project locks: it ranks every resource, data source and ephemeral resource page by its name and subcategory, reads the best thirty, and names the example sections that match with the types they combine, plus matching argument lines. "cloudfront logging v2" finds the distribution's "With V2 logging to S3" example and `aws_cloudwatch_log_delivery`'s "CloudFront Standard Logging (v2)", the `aws_cloudwatch_log_delivery_*` family a guess would miss. `terrafy mcp` serves it too.
- **Renames with every reference.** `tf_rename` renames a resource, data source, module call, variable, local or output: the block, every reference in the module (index, attribute and string interpolations kept), the inputs callers pass and the outputs they read, the variable files of a root module, and `terraform_remote_state` reads in other root modules. Resources and module calls get a `moved` block, older moved blocks stay as history and import blocks follow; a virtual plan must show only moves before anything is written.
- **Module extraction proven to change nothing.** The agent's `tf_extract_module` moves resources and module calls of a module (globs allowed) into a new child module: data sources and locals only they use move along, what they read from the rest becomes variables the call passes, what the rest reads from them becomes outputs (a list for count, a map for for_each), `depends_on` on them points at the module, aliased providers are passed with `configuration_aliases`, `path.module` becomes `path.root`, imports follow, and every object gets a `moved` block. A virtual plan of the result against the module as it is must show only moves before anything is written.
- **State splits proven to change nothing.** `terrafy split` and the agent's `tf_split` move resources and module calls into a new root module with what they use, outputs and `terraform_remote_state` reads for values that cross (one way only), `removed` blocks in the old root and `import` blocks by resource identity in the new one, and prove it: both modules validate, and the state split in two plans offline with no change on either side.
- **Rehearsals.** The agent's `sandbox_rehearse` and `terrafy rehearse --base origin/main` deploy the base version in the local sandbox, apply the change on top of its state, plan again and clean up: they show forced replacements, apply-time failures and perpetual diffs of a change before it merges, which a plan of the change alone cannot.
- **Tests that catch mistakes.** `/test modules/db` has the agent write `terraform test` files that only plan against mock providers. `tf_test_mutate` then breaks the module on purpose in a scratch copy (a CIDR opened to 0.0.0.0/0, encryption or deletion protection turned off, a validation removed), runs the tests on each mutant and reports the mutation score and the mistakes no test noticed, so the agent adds the missing assertions.
- **Pinned dependencies.** The agent's `tf_pin` and `terrafy pin` pin the git module sources of root modules to commits and their registry modules to exact versions, with a comment that says what they followed, and completes lock files that hold checksums for one platform only (`terraform providers lock` for Linux and macOS, amd64 and arm64), so CI on another platform does not fail. `--check` exits with 2 for CI, and the gate notes root modules that follow a git tag, which the agent then pins.
- **Pull request loop.** The `github` tool opens a pull request with the plan's blast radius and the gate's result, waits for its checks (`checks` with `wait`) and reads the logs of failed runs, reads the reviewers' comments on lines of the code (`review_threads`, unresolved first), and answers a thread (`thread_reply`) with what changed; follow-up commits go to the same branch, never by force.
- **Plan debugger.** `tf_plan_explain` works on the last plan of a module (offline plans against the local state too, which are never applied). With an address it shows the exact before and after of each attribute (secrets masked), which change forces the replacement, which values are known only after apply and why (the object they come from is created, replaced or read at apply), changes that are only JSON formatting or list order (the usual perpetual diff), and what the object reads and what reads it. With an expression it evaluates it with the plan's values, as `terraform console` would, or says which reference is unknown and why. Without either, it lists the replacements with their reasons and the formatting-only updates.
- **IAM simulation offline.** `tf_iam_simulate` answers "may this role do that?" from the code alone. It evaluates the identity policies (inline, attached, through groups), the permissions boundary, resource policies, Lambda permissions and KMS key policies as IAM does: an explicit deny wins, a key policy that does not name the account keeps IAM policies out. Values only apply knows stay holes, so a policy that refers to the same object matches exactly, and a literal ARN that may or may not match makes the verdict unknown instead of a guess. Without actions it summarizes each principal, with wildcards such as `dynamodb:*` expanded to their actions and access levels from the AWS service reference, and broad grants named. AWS managed policies it knows offline: AdministratorAccess and the Lambda and ECS execution role policies; others are reported as not known.
- **Global names checked before the apply.** `tf_names` checks the names the code gives that must be unique across all customers: S3 and Cloud Storage buckets through their public endpoints, Azure storage accounts, key vaults, container registries and web apps and Cognito domain prefixes through DNS, without credentials. Names built from variables are worked out with the environment's variable files; a name the project's own local state holds counts as its own, and one only known at plan is named as such.
- **Module documentation.** `tf_module_docs` writes a module's reference into its README.md from the code: requirements, providers, module calls, resources, inputs with type, default and whether they are required, outputs, and a Mermaid diagram of the dependencies. It goes between the markers terraform-docs uses, so hand-written parts stay and pipelines that run terraform-docs keep working.
- **Secrets out of the state.** `tf_write_only` rewrites every argument of a module that has a write-only twin in the locked provider's schema (`password` to `password_wo`, `secret_string` to `secret_string_wo`) with its `_wo_version`, and marks variables used only there `ephemeral`, so the secret never reaches the plan, the state or the agent's context. It names what still holds a secret, such as a `random_password` result or a variable an output reads.
- **A budget the gate enforces.** With Infracost installed, the quality gate prices every change of a turn: Infracost reads the module as the turn found it and as it is now, and a new module is priced whole. The agent hears what the change costs per month; over `[cost] max_monthly_increase` or `max_monthly_total` the gate blocks it, `tf_plan` marks the plan, and `tf_apply` refuses it.
- **Plans compared.** When a module is planned again in a session, `tf_plan` says what changed since its previous plan: an object that is no longer replaced, one that is now created, other planned values (secrets masked; a secret that changes says so, never its value). `tf_plan_compare` compares two plans object by object on request: a module's latest plan with its previous one, the latest plans of two environments (`envs/stage` with `envs/prod`, where the same change may replace the database in one and only update it in the other), or a plan JSON file such as one from CI.
- **Questions about what is deployed.** `tf_query` searches the states of every root module: by type and address globs, for objects with an attribute value that contains a text (`0.0.0.0/0`), with attribute paths (`tags.Name`, `ingress.*.cidr_blocks`), in the selected or a named workspace, and with `remote=true` also in remote states. Each object comes with the block that declares it, through local module calls, so one call answers where a cloud object such as `sg-0abc` is managed. Secrets never reach the model: the paths the state marks sensitive, the attributes the provider schema marks sensitive, and attributes whose names say they hold one are masked and never match.
- **Security of what is deployed.** `scan` with `deployed=true` runs the policy pack against the values in the states of the root modules instead of the code. It finds what variables and variable files set, which the code scan cannot see (`cidr_blocks = var.ssh_cidrs` in a module, `0.0.0.0/0` in prod's tfvars), names the code that declares each object, and honors the `terrafy:ignore` comments in that code. References between objects (a bucket and its public access block) are rebuilt from their ids.
- **Environment comparison.** `tf_envs` compares two environments, two root modules (envs/stage, envs/prod) or two workspaces of one: module versions and sources, provider constraints and locked versions, the Terraform version and backend, input values from the variable files (`<workspace>.tfvars` is found by itself), resources only one side's code declares, deployed objects only one side has, settings of deployed objects that differ, and secrets both environments hold with the same value. Values that differ only by the environments' names count as the same, and secret values are never shown. The `environment-promotion` skill uses it to promote changes one difference at a time.
- **Module upgrades.** The agent's `tf_module_upgrade` lists the registry module calls that are behind, and for one call compares the module's interface in both versions against the code: inputs the call sets that are removed or retyped, new required inputs, outputs the code reads that are gone, defaults that change under the call, provider requirements the lock file does not meet, and the breaking entries of the module's changelog in between, each with file and line.
- **Provider upgrades.** `terrafy upgrade aws --to 6` lists what a provider upgrade breaks before anything changes: the code is checked against the schemas of both versions, and the removed, newly required and deprecated arguments come with the provider's upgrade guide. `/upgrade aws 6` has the agent make the changes and pass the gate. Without a module named, every module that uses the provider is checked; the deprecations a module has already are listed with the new ones, and the provider's changelog between the versions adds what the schema does not show: every breaking change, and the notes, bug fixes and enhancements that name a type in use (upgrading hashicorp/random from 3.4.3 to 3.6.0 names the `bcrypt` truncation fix of `random_password`).
- **Drift with its author.** `terrafy drift` finds what changed outside Terraform with refresh-only plans, rates each change by what the next apply would undo, names who changed each object, when and through what client (console, CLI, SDK) from AWS CloudTrail, the Azure Activity Log or Google Cloud's audit logs, and keeps one GitHub issue up to date (`--issue`); a daily workflow example is included. The agent reads the same logs with `cloud_context` (op=history).
- **CI that holds up.** Every GitHub Actions workflow the agent writes is checked right away: actions pinned to commits, no long-lived cloud keys (OIDC instead), `init -lockfile=readonly`, no applies on pull requests or of a plan nobody saved, and token permissions set.
- **Pull request reviews.** `terrafy review` gates the modules a branch changed, warns about objects the branch would destroy, checks a changed module's interface against its callers in the repository (removed or new required variables, removed outputs, changed defaults, removed `moved` blocks), shows a virtual plan of every root module the branch changes, names the root modules that read a changed one's state through `terraform_remote_state` or `tfe_outputs` (and blocks when the branch removes an output they read), draws each module as a Mermaid graph, and comments on the pull request (`--post`, one comment that it updates).
- **Terragrunt and HCP Terraform.** Terragrunt units are planned and validated with terragrunt; modules that run in HCP Terraform are marked for the agent.
- **Sub-agents.** The `task` tool delegates exploration and independent reviews to sub-agents with a fresh context and read-only tools.
- **A guide for every project.** `terrafy init` collects facts from the files (modules, backends, versions, conventions, tooling) and writes an `AGENTS.md` that Terrafy and other coding agents follow.
- **Every model, your choice.** There is no default model: Terrafy offers every model your keys and local servers have, and you choose (`terrafy models` lists them).
  - Anthropic, OpenAI, DeepSeek, Gemini, Mistral, OpenRouter, Groq, xAI, Together, Fireworks, Cerebras, Moonshot AI, Z.ai, Qwen, MiniMax, Hugging Face, DeepInfra, SambaNova, the Vercel AI Gateway and NVIDIA, and any endpoint that speaks the OpenAI or Anthropic protocol.
  - Local models through Ollama, LM Studio or vLLM. Tool calls that smaller models break (raw newlines in strings, trailing commas, calls written as text) are repaired instead of failing, and a model with a small context window gets the core tools and loads others with `tool_search`, so the tool schemas do not fill its context.
- **Extensible.**
  - 25 built-in Terraform skills and custom slash commands.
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

## Security checks

The policy pack has two profiles. `baseline` is the default and covers open SSH and RDP, unencrypted databases, public buckets, wildcard IAM and TLS minimums. `cis` adds the CIS controls that are a matter of policy. Rules that implement a CIS control name it, with a benchmark version pinned per provider. Two independent sources confirmed the numbering of each pinned version. See [docs/policies.md](policies.md) for the rules, their sources and how to write your own.

When a rule conflicts with something you asked for, Terrafy keeps your requirement and documents the exception. For example, a website bucket must be public:

```hcl
# terrafy:ignore:TFY-AWS-007 static website bucket, public by design
resource "aws_s3_bucket" "site" {
  bucket = "www.example.com"
}
```

## The sandbox

`sandbox_apply` copies the module and points every AWS endpoint at a local emulator. It applies the copy with an empty environment that contains no real credentials. Then it runs your verification commands (for example `aws s3api get-bucket-encryption`) and destroys everything. Overrides pin the account ID, so a misconfigured endpoint fails instead of reaching a real account. Before the apply, objects in the emulator under the names the configuration gives (worked out with its variable values) are leftovers of earlier runs: they are removed, so the apply does not fail with "already exists", unless a run kept them on purpose (`keep`). After the destroy, a report names what stayed: objects still in the run's state, and objects of the run still in the emulator, such as the log group Lambda makes on its first invocation, which are removed. After the apply it plans once more: a configuration that converged plans no changes, and anything the second plan still changes is a perpetual diff that every later plan would show (a value the provider normalizes, two resources managing the same rules, `timestamp()` in an argument). Azure Verified Modules require the same apply-twice check of their modules.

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

- **Skills** are Markdown playbooks that the agent loads when a task matches. It has 25 built in, for example `aws-s3-secure`, `state-refactoring`, `import-existing`, `provider-upgrade` and `drift-remediation`. Add your own in `~/.terrafy/skills/<name>/SKILL.md` or, for a trusted project, in `.terrafy/skills`.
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

## Evaluation

`terrafy eval` measures the agent on Terraform tasks for AWS, Azure and Google Cloud and compares it with a general coding agent that uses the same model and harness without the Terraform engine. The tasks range from secure greenfield builds and requests that say nothing about security to refactors with `moved` blocks, imports, provider upgrades, `terraform test` suites, large multi-service platforms and repositories with several modules and environments. Each run is checked stage by stage on a fresh copy: syntax, `terraform validate`, intent checks written in Rego, high security findings and, where asked, `terraform test`.

Latest results with DeepSeek Flash (details in [evals/results](../evals/results/README.md)):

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
