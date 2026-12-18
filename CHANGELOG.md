# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- `terrafy eval` runs other coding agents on the same tasks, start states and checks as Terrafy:
  `--variant hermes,opencode,claude-code` takes them from `evals/agents.yaml` (Hermes Agent, OpenCode, and Claude
  Code through DeepSeek's Anthropic endpoint). Each run gets a fresh home of its own, keeps only the model's API key
  and, on macOS, runs in a sandbox that allows writes only to temporary folders. Tool calls, requests and tokens are
  read from the output of Claude Code and OpenCode; the report names each agent's version.
- The quality gate checks the network wiring of workloads in a VPC, offline: a Lambda function or ECS service whose
  subnets have no route to a NAT gateway and whose VPC has no endpoint for a service it calls (read from its role) is
  reported, as is a Fargate task that cannot reach what it needs to pull its image from ECR or to send `awslogs` logs.
  Routes, route table associations, the main route table, gateway endpoints per route table and interface endpoints
  with private DNS count; a configuration that leaves any of them to another module is not judged.
- The network stage also reports a Lambda function or ECS service whose security groups have no egress rule at all,
  inline or as separate rule resources: Terraform removes the allow-all egress rule AWS gives a new security group, so
  such a workload cannot send anything.
- Policy TFY-GEN-003: a password, token or key that a boot script assigns as a literal (`DB_PASSWORD=...`,
  `password: ...` in cloud-init or compose files, `--password ...`) is a secret in code, like the database password
  argument TFY-GEN-001 already reports. It reads `user_data`, `user_data_base64`, `custom_data` (also base64),
  `metadata_startup_script` and Google Cloud startup scripts in `metadata`, and the source text of scripts that are
  not known statically, such as `base64encode(<<-EOT ...)`. Values the script reads at boot, placeholders and
  Terraform references do not count, and the finding names the variable, never the value.
- `terrafy review --fail-on-destroy` exits with 2 when the branch would destroy or replace existing objects: objects
  the gate sees removed, modules the branch deletes and replacements in the virtual plans. Without it such destroys stay
  warnings in the summary, as before. The GitHub action passes it with `fail-on-destroy: true`.
- `terrafy scan`, `check` and `review` say in `--help` what each exit code means, and docs/usage.md has one table of
  them for CI: `scan` fails only with `--fail-on`, so pass it there.

### Fixed

- The IAM simulation no longer answers "allowed" when a deny with conditions covers the request, such as a bucket
  policy that denies requests from outside a VPC endpoint: it cannot check request context offline, so the verdict is
  conditional and names the deny. Trust policies and the resource policies that let AWS services deliver to a queue,
  topic or function follow the same rule.
- The IAM simulation reads `NotPrincipal`. A bucket policy that denies everyone except an admin role used to deny
  nobody, so other roles were reported as allowed; such a deny now applies to every principal it does not list. When
  the list names the role or its account, the verdict is unknown, since IAM also matches the role's session.
- The IAM simulation knows IAM policy variables such as `${aws:username}` in resource ARNs (written `&{aws:username}` in
  `aws_iam_policy_document`). AWS fills them in for each request, so a grant on `home/${aws:username}/*` used to read
  as denied for every object and a deny with a variable never applied; both now make the verdict unknown where the
  variable decides.
- `terrafy plan` without cloud credentials and without a local state said nothing of its own: it printed Terraform's
  credentials error twice, once as Terraform printed it and once as its own error. It now says once what is missing
  (no usable credentials and no `terraform.tfstate` to plan offline against, or why the offline plan is not possible)
  and names `terrafy diff` and `terrafy check`, which need no credentials. The real plan still runs first, so
  credentials from an instance or workload role keep working. Any other failed plan names Terraform's output above
  instead of repeating it, and `terrafy plan --help` states what the offline plan needs.
- `terrafy eval` starts its runs in order. Every run used to wait for a slot in a goroutine of its own, and those
  start in no fixed order, so state tasks (queued last on purpose) could take the slots early and wait for their start
  states while runs that need none waited behind them. With several rounds sharing the emulator, a round stood still for
  many minutes.
- `terrafy pin` and `tf_pin` take the module version `terraform init` installed only while the module call still names
  the same registry module and a constraint that version meets. A version installed before the constraint or the
  source changed used to be written anyway, so `~> 6.0` could become `5.8.1`. Such a call now gets the newest matching
  version from the registry, or stays unchanged with the reason when the registry cannot answer.
- Pinning a git module source with `depth` to a commit removed nothing, and `terraform init` then failed: a shallow
  clone takes a branch or tag name only. `terrafy pin` and `tf_pin` now remove a `depth` that asks for a shallow clone
  when they write a commit, and say so; a source already on a commit with `depth` gets the same change. The
  subdirectory and the other parameters stay.
- Adding a `version` to a single-line module block (`module "vpc" { source = "..." }`) left an invalid file that
  `terraform init` rejected ("Invalid single-argument block definition"), and a comment after `source` moved to the new
  line. `terrafy pin` and `tf_pin` now write such a block on several lines, add the argument after the line of
  `source`, lay out the changed block as `terraform fmt` does, and parse every changed file again before writing: when
  a file would not parse or lacks a new value, no file is changed.
- `terrafy pin --check` exited with 0 when a module call's git ref or registry range could not be resolved and nothing
  else needed a change, so a CI job passed although the check did not cover that call. It now exits with 1 when the
  check is incomplete, 2 when something needs a change (even if the check is incomplete too) and 0 only when
  everything was checked and is pinned. The report ends with what was not checked, and `--json` adds `complete`.
- `terrafy pin` and `tf_pin` stopped with a panic on a lock file with a number or a bool among a provider's `hashes`,
  and passed a lock file that did not parse as fine. Nulls, a string instead of a list and hashes without a scheme
  were reported as checksums for one platform. Such lock files are now named with the line of each problem (JSON
  `lock_errors`), and `pin --check` exits with 1 for them unless something else needs a change.
- Plan comparisons (`tf_plan_compare`, and what `tf_plan` says changed since the previous plan) compare planned values
  in full. Values were cut to 60 characters before they were compared, so two policies that differ only after their
  first 57 characters counted as the same and the change went unreported. Long values are still shortened for display;
  when two of them start the same, both show the part where they differ. Text outside ASCII is no longer cut in the
  middle of a character.
- Plan comparisons tell the two orders of a replacement apart. An object that one plan destroys before it creates the
  replacement and the other plan creates before it destroys the old one (`create_before_destroy`) counted as replaced
  the same way in both and went unreported; the comparison now says `replace (destroy before create)` or
  `replace (create before destroy)`.

## [0.5.0] - 2026-12-17

Terrafy now checks what a change does before anyone applies it, without credentials: the quality gate plans a changed
module against the start of the turn, with the real AWS provider for replacements; checks every root module that uses
a changed module or reads its state; simulates IAM offline, so a role a service cannot assume, a permission a workload
lacks or a delivery between services that its target's policy does not let in is found before the apply; prices the
change against a budget; and enforces the team's standards. For the work after the first deploy the agent gains
questions about what is deployed, environment comparisons, drift with its author, plan explanations and comparisons,
renames, module extraction and state splits proven by a plan, provider and module upgrades with their changelogs,
secrets moved to write-only arguments, and module documentation. There is no default model any more, more providers and
small or local models work, a desktop app is in beta, and `terrafy update` (or `/update`) keeps Terrafy current.

### Changed

- Notes of a passing quality gate that the user must hear are passed on: IAM wiring problems, the monthly cost of a
  change, findings and destroys that were there before the turn, a destroy kept on purpose, a plan without a comparison
  with the start of the turn, and suppressions the user should agree to. The agent gets one more step, once per turn,
  to tell the user; before, a passing gate dropped every note and the interface showed only their number.
- Offline plans are compared too: without cloud credentials `tf_plan` plans against the local state, and now says
  what changed since the previous offline plan of the module; `tf_plan_compare` compares offline plans with each
  other, never with a plan that read the cloud.
- Terrafy has no default model. Without `model` in the configuration or `--model`, the interface lists every model
  that the keys and running local servers offer and saves the choice; before, it picked the first provider with a
  key, in a fixed order, with a built-in model. `terrafy -p`, `terrafy eval` and the agent action need the model
  named (the action's `model` input is now required).

### Added

- The IAM wiring check of the gate also covers deliveries between services: S3 event notifications (with the key
  policy of an encrypted queue or topic), SNS subscriptions, EventBridge targets (through the target's role when it
  has one), API Gateway integrations, CloudWatch Logs subscription filters and Lambda targets of load balancers each
  need the receiving function, queue or topic to let the sending service in; a missing grant is reported with the
  `aws_lambda_permission` or policy statement to add. `iamsim.ServiceMay` evaluates service principals.
- `/update` installs the latest release from inside the interface, as `terrafy update` does; the new version runs
  from the next start. The notice of a new release names it.
- The `runbooks-and-decisions` skill: an operations runbook for a root module written from its code (what runs,
  deploying, health, backups and restore, rollback, access and secrets, known problems, a placeholder for contacts),
  and architecture decision records in the project's ADR directory, which later sessions read and follow.
- A budget: `[cost] max_monthly_increase` and `max_monthly_total`. With Infracost installed, the quality gate prices
  each change of the turn and blocks one over the limits, and otherwise tells the agent what it costs per month;
  `tf_plan` marks a plan over them and `tf_apply` refuses it. An untrusted project may set or lower the limits only.
- `terrafy update` installs the latest release (or `--version` a given one) in place of the running binary: the
  archive is checked against the release's checksums, the new binary must run and report its version, and it takes
  the old one's place in one rename. `--check` exits with 2 when a newer release exists. The interface mentions a new
  release once a day (`TERRAFY_NO_UPDATE_CHECK=1` turns that off). `go install` builds now report their module version.
- Plans compared: `tf_plan` says what changed since the module's previous plan in the session (actions, reasons for a
  replacement, planned values, secrets masked), and `tf_plan_compare` compares a module's latest plan with its
  previous one, with another environment's latest plan, or with a plan JSON file. Also served over MCP.
- The quality gate checks the IAM wiring of the workloads a turn touched, offline: a role handed to a service whose
  trust policy does not let that service assume it blocks, and permissions a workload needs and its role lacks are
  reported (event source mappings with the queue's KMS key, a function's VPC, dead-letter queue and logs, an ECS
  task's images, logs and secrets). The requirements follow the AWS documentation and the AWS managed policies.
- `tf_policy_test` proves the team's own Rego rules: it compiles a directory with the pack's helpers (errors with file
  and line), runs it on fixture modules, compares the reported rule ids with the expected ones, and says whether the
  gate runs the directory yet. The policy-authoring skill uses it. Also served over MCP.
- The `github` tool closes the pull request loop: `checks` with `wait` waits until no check is pending, `review_threads`
  reads the inline review comments on lines of the code (unresolved first, with comment ids), and `thread_reply`
  answers a thread. The system prompt describes the loop from the pull request to the addressed reviews.
- `tf_plan_explain` debugs the last plan of a module: the exact before and after of each attribute, which change forces
  a replacement, which values are known only after apply and why, updates that are only JSON formatting or list order
  (perpetual diff candidates), what an object reads and what reads it, and expressions evaluated with the plan's
  values. Offline plans against the local state are kept for it, never for `tf_apply`.
- Sandbox hygiene: `sandbox_apply` removes leftovers of earlier runs under the configuration's names before the
  apply (they made it fail with "already exists"), keeps what another run kept on purpose, and ends with a destroy
  report: objects still in the run's state, and objects still in the emulator, such as the log group Lambda makes on
  its first invocation, which it removes.
- `tf_iam_simulate`, an offline IAM simulator: whether a role or user of the module may do an action on a resource,
  from identity policies, groups, the permissions boundary, resource policies, Lambda permissions and KMS key policies,
  with values only apply knows kept as holes (allowed, conditional, explicit-deny, denied or unknown, with the deciding
  statements). Without actions it summarizes each principal with wildcards expanded and broad grants named. Also served
  over MCP.
- Three team standards: `require_cmk` requires customer managed KMS keys on AWS data stores (buckets through their
  encryption configuration), `allowed_module_sources` limits module calls to glob patterns besides local modules, and
  `protected` names environments (root modules, or workspaces as `dir:workspace`) that `tf_apply` never applies. The
  gate enforces the first two; the agent reads all three before it writes code.
- `tf_names` checks globally unique names before an apply fails on them: S3 and Cloud Storage buckets through their
  public endpoints, Azure storage accounts, key vaults, container registries and web apps and Cognito domain prefixes
  through DNS, without credentials. Names come out of the environment's variable files; names the project's local
  state holds are its own. `terrafy mcp` serves it.
- `tf_module_docs` writes a module's reference into its README.md: requirements, providers, module calls, resources,
  inputs, outputs and a Mermaid dependency diagram, between terraform-docs' markers so the rest of the README stays.
  The module-authoring skill runs it before a module is done.
- `tf_write_only` moves secrets into write-only arguments: every argument with a write-only twin in the locked
  provider's schema is rewritten with its `_wo_version`, and variables used only there become `ephemeral`; what still
  holds a secret (a `random_password` result, a variable an output reads) is named. `tf_state` op=secrets points at it.
- `tf_upgrade` checks every module that uses the provider when no module is named, lists the deprecations a module
  has already next to the new ones, and reads the provider's changelog between the versions: every breaking
  change, and the notes, bug fixes and enhancements that name a resource or data source type in use.
- `ask_user` takes several questions at once, each with options and a recommended default: the decisions a new system
  needs (compute, region, budget, compliance) cost one round trip instead of one each. The recommendation comes first
  and says so; without a user (a headless run) the defaults stand and the agent states them as assumptions.
- `tf_rename` renames a resource, data source, module call, variable, local or output with every reference: in the
  module (index, attribute and interpolations kept), in calling modules (inputs passed, outputs read), in the variable
  files of a root module, and in `terraform_remote_state` reads of other root modules. Resources and module calls
  get a `moved` block; a virtual plan must show only moves before anything is written.
- Confused deputy rules: TFY-AWS-029 flags resource policies (buckets, queues, topics, keys, secrets, repositories)
  that let an AWS service in without `aws:SourceArn`, `aws:SourceAccount` or an organization condition, and
  TFY-AWS-030 Lambda permissions for a service principal without `source_arn` or `source_account`.
- Exceptions can end: `until=2027-03-01` in a `terrafy:ignore` comment makes it hold through that day; after it, the
  finding counts again and the gate and `scan` name the exception that ended.
- Findings the configuration meets in a way the scanner does not know are left out and named: a CloudFront
  distribution with standard logging v2 (`aws_cloudwatch_log_delivery_source`) is no longer reported as without
  logging.
- `tf_mocks` writes mock data for `terraform test`: `tests/mocks/<provider>/terrafy.tfmock.hcl` with plausible values
  for every attribute the module reads (ARNs of the right service, valid policy JSON, CIDR blocks, Cognito pool ids,
  EC2 ids, domain names, endpoints), and the `mock_provider` blocks that use it. A Lambda module's test that fails
  with plain mocks on the random role ARN and policy JSON passes with it. Mocked and virtual plans now give each
  service its own ARN format instead of one IAM role ARN for every attribute.
- `tf_search` finds which resources, data sources and ephemeral resources fit a need, across a provider's whole
  documentation for the locked version: it ranks pages by name and subcategory, reads the best thirty in parallel,
  and names the example sections that match with the types they combine. "cloudfront logging v2" finds the
  distribution's V2 logging example and `aws_cloudwatch_log_delivery`, which the agent had to discover by trial.
  `terrafy mcp` serves it.
- Conventions learned from the code reach every session: tag keys and where they come from, `default_tags`, how
  names start, labels in child modules, file layout, variable types and descriptions, version pins, the state
  backend with its key pattern and locking, shared and registry modules, `for_each` or `count`, and KMS keys. Each
  needs three examples and a clear majority. The gate notes new resources that depart from them.
- Architecture decision records (`docs/adr`, `docs/decisions`, `adr` and the like) are listed in every session by
  title, for the agent to read before a change they concern.
- `tf_extract_module` moves resources and module calls of a module into a new child module without destroying
  anything: data sources and locals only they use move along, what they read from the rest becomes variables the
  call passes, what the rest reads from them becomes outputs (a list for count, a map for for_each), `depends_on`
  on them points at the module, aliased providers are passed, `path.module` becomes `path.root`, import blocks follow,
  and every object gets a `moved` block. A virtual plan of the result against the module as it is must show only
  moves; `write=true` writes the files.
- `scan` with `deployed=true` checks what is deployed: the policy pack against the values in the states of the root
  modules (local states, remote ones with `remote=true`), which include what variables and variable files set and the
  code scan cannot see. Each finding names the code that declares the object, `terrafy:ignore` comments in that code
  apply, and references between objects (a bucket and its public access block) are rebuilt from their ids.
- `tf_plan` with a workspace and without `var_files` uses the variable file named after the workspace
  (`env/prod.tfvars` and the like) and names it in the result; before, the plan ran without the values the team
  passes for that environment.
- `tf_envs` compares two environments (two root modules, or two workspaces of one): module versions and sources,
  provider constraints and locked versions, the Terraform version and backend, input values from the variable files,
  resources only one side's code declares, deployed objects only one side has, settings of deployed objects that
  differ, and secrets both environments hold with the same value, which it never shows. Values that differ only by
  the environments' names count as the same. A new built-in skill, `environment-promotion`, promotes changes with it.
- `tf_query`, questions about what is deployed: it searches the states of every root module (or the ones named) by
  type and address globs, for objects with an attribute value that contains a text, with attribute paths such as
  `tags.Name` or `ingress.*.cidr_blocks`, in the selected or a named workspace, and with `remote=true` also in remote
  states. Each object comes with the block that declares it (file and line, through local module calls), so one call
  answers where a cloud object such as `sg-0abc` is managed. Values the state or the provider schema marks
  sensitive, and attributes whose names say they hold a secret, are masked and never match; invisible characters in
  state values are shown as markers. Local states are read without asking, as code is; pulling a remote state asks.
- Read-only sub-agents may use `tf_eval`, `tf_query` and `tf_module_upgrade`; `terrafy mcp` serves `tf_query` and
  `tf_module_upgrade`.
- Terrafy Desktop (beta), a native app (Wails, the system web view) around the same agent, next to the terminal
  interface, which stays as it is: projects and conversations in a sidebar, search over them (⌘K), the agent's steps
  folded under *Worked for…* with diffs, plans and gate stages inside, chips for the files a turn changed and the
  gate's verdict, a side panel with changes, gate, tasks and session, approvals and questions as sheets, the model
  picker without a default, and dark and light appearance. Conversations started in one interface continue in the
  other. Nothing listens on the network: the window calls the session in process.
- `tf_module_upgrade` for registry module upgrades: an overview of the module calls that are behind (and by how many
  major versions), and for one call a comparison of the module's interface in the version in use and the target
  version against the calling code, with file and line: removed or retyped inputs the call sets, new required inputs,
  outputs the code reads that are gone, defaults the call relies on that change, provider requirements the lock file
  does not meet, and the breaking entries of the module's changelog in between.
- Terrafy uses the Terraform version a project needs: when the installed one does not meet the project's
  `.terraform-version` or the `required_version` of its modules, or none is installed, it takes a matching release
  from its cache or downloads the newest that fits from releases.hashicorp.com with HashiCorp's `hc-install`
  (checksum and signature verified), and says so. `terraform.install = "off"` keeps the installed binary; a binary
  set in the configuration is always used as it is. `terrafy doctor` shows what the project asks for.
- Models with a small context window work: below 48,000 tokens the model is offered the core tools and
  `tool_search`, which finds and loads the others when needed (the schemas of all tools take about 9,000 tokens); a
  tool the instructions name runs when called and is offered from then on. `context.tools` sets `auto`, `all` or
  `core`.
- Team standards in `[standards]`: `required_tags` (labels on Google Cloud) on every resource whose provider schema
  takes them, with AWS `default_tags` and Google `default_labels` counted (for a child module those of every root
  module that calls it), and `allowed_regions` for providers and resources. The quality gate blocks violations, and
  the agent's instructions list the standards, so it writes compliant code from the start.
- The quality gate checks the root modules that read a changed root module's state (`terraform_remote_state`,
  `tfe_outputs`): an output they still use that the change removes blocks, and a new output they read comes with the
  order to apply the two in. `terrafy secrets` and `tf_state` op=secrets word a `String` SSM parameter as most likely
  configuration (the provider marks every parameter value sensitive) instead of advising a write-only argument.
- The quality gate names the outputs a change removes from a root module: other root modules' remote state, CI jobs
  and scripts read them, so the agent says so or keeps them when the user did not ask to remove them.
- CLI workspaces: `tf_plan` and `tf_state` take the workspace to use (through `TF_WORKSPACE`, so the selected one
  stays as it is), a plan in a root module with several workspaces names the one it planned, and `tf_apply` applies
  a plan in the workspace it was made for.
- `tf_pin` completes lock files that hold checksums for one platform only, as a plugin cache or a mirror writes them:
  it runs `terraform providers lock` for linux and darwin, amd64 and arm64, instead of naming the command, so CI on
  another platform does not fail. `check=true` still only reports.
- `sandbox_rehearse` lets the agent rehearse a change to a deployed AWS root module in the local sandbox, as
  `terrafy rehearse` does: the module as it was (the start of the turn, a git revision, or HEAD) is deployed, the
  change applied on top, planned again and destroyed, which shows forced replacements and failures only an apply on
  existing infrastructure finds.
- `tf_eval` evaluates expressions in a module's context, offline: each becomes an output of a copy of the project that
  is planned with every provider mocked, with variable values the agent chooses (others get placeholders). Values
  that depend on variables, locals, mocked data sources and functions come back; what needs a resource's attributes
  is known after apply; an expression that fails reports its error without stopping the others. The agent checks
  nested `for` expressions, `for_each` keys and `cidrsubnet` layouts instead of working them out. Also offered over
  `terrafy mcp serve`.
- The agent remembers what you teach it: a `memory` tool saves conventions, preferences and corrections in one
  sentence each, in the project's `.terrafy/memory.md` (shared with the team when committed) or in the user's
  memory across projects, and every later session starts with them. Entries that look like credentials are refused.
- Evaluation tasks for what the agent should do by itself: split a root module into two states while it keeps every
  object (`state-split-root-module`), pin module sources to what init gets today (`implicit-pin-modules`), and name
  the secrets a leaked state holds and keep them out of it (`brownfield-secrets-in-state`). Policies see the version
  constraint of module calls (`input.modules[].version`).
- Tool calls of weaker and local models work: JSON that breaks in known ways (raw newlines or tabs in strings,
  trailing commas, Python's `True`/`False`/`None`, a code fence, an object encoded twice) is repaired before the tool
  runs, instead of costing a round with an error; JSON that was cut off is not completed. Tool calls a model writes
  as text in the `<tool_call>` format, which servers without a tool call parser for the model pass through, run as
  calls when they name an offered tool.
- The quality gate checks a changed module where it lands: every root module that uses it, directly or through other
  modules, is validated and planned virtually against the start of the turn (three at most, the others are named).
  A variable removed that a caller passes, a new required one it does not, or an output removed that it reads blocks
  in that root module, and the agent hears what the change does to the objects of each environment.
- `terrafy models [provider]` lists the chat models of every provider with a key and every local server that runs,
  with context window and price where the provider says; `/model` offers them too. Models a provider lists bring
  their limits into Terrafy, so a model this build does not know still gets the right context window.
- Built-in providers for Cerebras, Moonshot AI, Z.ai, Alibaba Cloud Model Studio (Qwen), MiniMax, Hugging Face,
  DeepInfra, SambaNova, the Vercel AI Gateway and NVIDIA, each with its usual key variable.
- The agent uses the new capabilities itself: `tf_pin` pins module sources (the gate's note about a git tag leads to
  it), `tf_state` with op=secrets lists the secrets a state holds, and the CI, security and module skills say when to
  use these and `sandbox_apply` with `iam: true` for the pipeline's role.
- The quality gate plans a changed module against the start of the turn (a virtual plan) when the module existed then:
  it replaces the mocked plan stage, proves refactors that only move objects, tells the agent what the change does to
  existing objects (updates with their arguments, replacements the real AWS provider forces, destroys of objects whose
  `prevent_destroy` went with their block) and suggests moved blocks. Replacements and such destroys block once, like
  other destroys. The agent checks its own change without anyone running a command.
- Virtual plans name replacements for AWS: after the mocked plan, the real AWS provider plans the change offline against
  the same state (fake credentials, no refresh, data sources with their mocked values), and an update it would replace
  shows as a replacement with the argument that forces it, such as a new bucket name. Only replacements forced by an
  argument the change changed count, so placeholder values in the mocked state cause none.
- `terrafy secrets [dir]` lists the sensitive values a state holds in plain text (attributes Terraform marked sensitive
  that have a value, and sensitive outputs), never printing a value, with how the provider version in use keeps each
  out: a write-only argument or an ephemeral resource. After an incident at the state's host it is the list to rotate.
- `terrafy doctor` lists the features that depend on the Terraform version (virtual plans, write-only arguments,
  imports by resource identity, removed blocks) and what each needs.

- `terrafy explain --virtual [dir]` explains a virtual plan of the branch by cause: no plan file, credentials or state
  needed.
- State splits: `terrafy split [dir] --move <resources> --to <dir>` and the agent's `tf_split` move resources and module
  calls into a new root module. What they use comes along; values that cross become outputs and
  `terraform_remote_state` reads, one way only (a split where each side reads the other is refused); the old root gets
  `removed` blocks with `destroy = false`, the new one `import` blocks for every instance in the state, by resource
  identity where the provider records one, and a backend with its own key. The split is proven in a scratch copy: both
  modules validate, and the state split in two plans offline with no change on either side.

- Deployment roles from the sandbox: `terrafy iam [dir]` and `sandbox_apply` with `iam: true` record the AWS
  provider's requests while the module is applied, planned again and destroyed in the local emulator, and write a
  read-only plan role, an apply role and a destroy role. The AWS service reference names the actions that authorize
  each operation (`HeadBucket` is authorized by `s3:ListBucket`); requests it does not know are listed. `--out` writes
  the policies as JSON files.

- Drift with its author: `terrafy drift` names who changed each drifted object last outside Terraform, when, with
  which operation and through which client (console, CLI, SDK), read-only from AWS CloudTrail, the Azure Activity Log
  or Google Cloud's Admin Activity audit logs through the cloud CLIs; Terraform's own changes are recognized and
  skipped. `--who=false` leaves it out. The agent's `cloud_context` gets op=history for the same lookup, and the
  drift-remediation skill asks for it before deciding what to keep.
- `terrafy pin` pins the git module sources of root modules to commits (`git ls-remote`, annotated tags to their
  commit) and their registry modules to exact versions (the version `init` installed, or the newest match), with a
  comment that says what each followed; child modules keep their ranges. It lists lock files whose providers have
  checksums for one platform only, and `--check` exits with 2 for CI. The quality gate notes root modules that follow a
  git tag, which can move.
- `tf_diff` works without git: `base` = `turn` (the default outside a git repository) compares the working tree with
  the files as they were when the turn began, so the agent proves its own refactors in any directory.

- Exclusions and globs for targeted plans: `terrafy plan --exclude module.legacy` and `tf_plan` with `exclude` plan
  everything else with `-target` flags from Terraform's dependency graph and the state, and leave out what depends on
  an excluded resource too, since a target would pull it back in; both are named. Targets take globs
  (`module.*.aws_s3_bucket.logs`), and `terrafy plan` has `--target`.
- `terrafy review` shows a virtual plan of every root module the branch changes, directly or through a module it
  calls (`--virtual-plans`, three by default), and names the root modules that read a changed one's state through
  `terraform_remote_state` or `tfe_outputs` (S3, GCS, Azure, HCP Terraform and local states). A branch that removes an
  output they read blocks the review; a changed value is pointed out.

- Virtual plans: `terrafy diff --base origin/main` and the agent's `tf_diff` show what a change does to every object of
  a root module without credentials, state or cloud, for every provider. The base version is applied with mocked
  providers into a test state and the working tree is planned against it, so Terraform follows `moved` and `removed`
  blocks itself: a refactor proves that it only moves objects, and every other change shows with the arguments it
  changes, policy documents by statement. Mock values name their object, so a reference that switches objects shows;
  destroyed objects that match new ones come with the `moved` block to add, and a destroy of an object whose
  `prevent_destroy` went with its block is flagged. Needs Terraform 1.11 or later; `terrafy mcp serve` offers it too.

### Fixed

- When the module as the turn found it did not plan (a change that also moves a provider to a new major version),
  the gate fell back to a plan of the module alone and reported the plan stage as passed, though no replacement of an
  existing object was checked. It now says so, and asks for a plan against the deployed state before an apply.
- A change to a shared module was planned against the states of the root modules that use it only with mocked
  providers, which do not know which changes replace an object. The gate now also plans each of them against its
  local state with the real provider: renaming queues in `modules/queues` blocks when `envs/prod` has them deployed.
- The quality gate blocked on findings the module already had, as soon as the turn edited their file: in a dogfood
  run the agent raised a module version and was made to encrypt an unrelated, deployed database, which replaces it.
  Findings the module had when the turn began are notes now (the gate scans the turn's starting point again when
  something would block). Destroys and replacements that a plan of the module as the turn found it shows against the
  same local state are reported as earlier differences between code and state instead of blocking the change.
- A relative `TERRAFY_HOME` broke the offline plans against a local state, which write their plan below it from
  another directory; the destroy check then fell back to the static comparison and missed replacements. The
  directory is made absolute.
- Error samples in evaluation results show the home directory as `~`: the results are published, and the path named
  the person who ran them.
- `terrafy split` after a review of its code:
  - its proof no longer plans a module that reads other states through `terraform_remote_state`, which could have
    reached a real backend; offline plans read only local remote states;
  - a new root whose state key would equal the old one's, or a backend whose key is not in the configuration, is
    refused;
  - variables and locals that provider blocks and moved outputs read come along;
  - `[count.index]` and `[each.key]` references cross the cut;
  - `depends_on` entries to the other side are dropped;
  - import blocks for moved objects move along;
  - local module sources point at the same directory from the new root;
  - outputs of values the state marks sensitive are sensitive;
  - provider blocks configured from objects and `replace_triggered_by` across the cut are refused with why.
- Virtual plans: `terraform_remote_state` defaults take the shape the module reads (lists, maps, objects); a module
  call named `test` is planned like any other; a file that does not parse no longer stops the plan; a missing lock
  file after init stops it, since the providers to mock would be unknown.

- `tf_diff` with the turn as base, and the gate's destroy check, now compare with a snapshot of the project's
  Terraform files taken when the turn begins. Files the agent moved or deleted through the shell were missing from
  the base before: evaluation round 31 found a virtual plan that failed after a module directory was removed with
  `rm`, and the destroy check did not see resources of a file deleted that way.

- The install script says that Terrafy needs terraform or tofu only when neither is on the PATH. Before, it said
  so after every install, which read like a warning when Terraform was there.

## [0.4.0] - 2026-12-15

Terrafy now works in pull requests and issues: with the agent action, a comment with `@terrafy` by someone with write
access makes Terrafy do the task in CI, check it with the quality gate, push the change and reply.

### Added

- The agent action (`SomnaiseResearch/terrafy/agent`): a comment with `@terrafy` by someone with write access makes
  Terrafy work on the pull request or issue in CI, check its changes with the quality gate, push them (on an issue to
  a new branch with a pull request) and reply. It never runs on pull requests from forks, never commits state, plans or
  `.terraform`, and never applies. An example workflow is in `docs/examples/terrafy-agent.yml`.

## [0.3.0] - 2026-12-15

Terrafy now explains plans by their cause, rehearses a change on top of the deployed version, proves with mutants that
tests catch mistakes, finds secrets the state would hold, checks a module's interface against its callers and the CI it
writes, warns before planning against an older state, sees diagrams in the project, runs long commands in the background,
and asks for what the Terraform guides agree on from the start.

### Added

- A state check before every plan: when the local `terraform.tfstate` is older than its backup, comes from another
  history (lineage), or is older than a serial Terrafy saw before, `tf_plan` and `terrafy plan` say so first, and the
  approval of a real apply lists it. A plan against an older copy of the state destroys or recreates what was deployed
  since; only the lineage and serial are read.
- `terrafy explain plan.json --base origin/main` groups a plan's changes by their cause in the branch: a changed
  resource block, a variable or local they use (through other locals and `.tfvars` files too), a module call's inputs or
  a local module's source. Changes nothing in the branch explains come first and make it exit with 2.
- Workflows the agent writes are checked right away (TFY-CI-001 to 007): actions not pinned to a commit, long-lived
  cloud keys instead of OIDC, `terraform init` without `-lockfile=readonly`, applies on pull request triggers, a
  `pull_request_target` checkout of the pull request's code, jobs without token permissions, and applies without a saved
  plan. The agent sees each finding with its line and the fix.
- `terrafy rehearse [dir] --base origin/main` applies the base version of a module in the local AWS sandbox, then plans
  and applies the working tree on top of that state, plans once more and destroys everything. It shows what a change does
  to infrastructure that already exists: forced replacements, failures only an apply finds, perpetual diffs. Exit code 2
  when the change replaces or deletes something critical or fails to apply.
- `terrafy review` checks a changed module's interface: it compares variables, outputs and `moved` blocks with the base,
  and checks every module in the repository that calls it. A caller that sets a removed variable, misses a new required
  one or reads a removed output blocks the review with its file and line; changed types and defaults and removed `moved`
  blocks are warnings, and a breaking change without callers in the repository asks for a new major version.
- `terrafy review` also checks the modules whose variable files (`.tfvars`), lock file or tests a branch changes; a
  branch that only changed `prod.tfvars` used to report no Terraform change.
- TFY-AWS-027 notes databases and tables without deletion protection (RDS instances and clusters, DocumentDB,
  DynamoDB), and TFY-AWS-028 flags an RDS database that nothing protects: no deletion protection and no final
  snapshot, so a destroy also takes its automated backups.
- Mutation testing for Terraform: `tf_test_mutate` breaks a module on purpose in a scratch copy (a CIDR opened to
  0.0.0.0/0, a security setting turned off, a variable validation removed, other booleans flipped), runs its `terraform
  test` files on each mutant and reports the mutation score and the mistakes no test noticed. It refuses tests that would
  create real resources. `/test` has the agent write plan-only tests with mock providers and strengthen them until the
  score stops improving.
- The gate finds secrets the state would hold although the provider version in use can keep them out: a sensitive
  argument with a write-only twin (`password` and `password_wo`), a data source that reads secrets and exists as an
  ephemeral resource (`aws_secretsmanager_secret_version`), and a generator such as `random_password`. It reads this from
  the exact provider schema, notes it after every write and in the gate, and names the Terraform version each needs.
- The sandbox plans again after every apply. A configuration that converged plans no changes; whatever the second plan
  still changes is a perpetual diff that every later plan would show, and the agent gets each such resource with the
  changed attributes and the usual causes.
- TFY-AWS-026 flags container images without a fixed version (no tag, `latest`, no digest) in ECS task definitions and
  Lambda functions: the same Terraform can otherwise deploy different code, and a rollback does not return to the old
  image. A registry port (`registry:5000/app`) is not taken for a tag.
- Background shells: the agent runs long commands (a slow plan, a test suite, a local server) with
  `run_in_background`, reads their new output with `shell_output`, stops them with `kill_shell` and is told when they end.
  The status line counts the running ones (`auto mode on · 1 shell`), `/shells` lists them, shows their output and stops
  them, and Terrafy stops them when it exits.
- An install script for macOS and Linux: `curl -fsSL https://raw.githubusercontent.com/SomnaiseResearch/terrafy/main/scripts/install.sh | sh`
  installs the latest release (or `TERRAFY_VERSION`) after checking the archive against the release's checksums.
- The agent sees images in the project: its read tool shows a PNG, JPEG, GIF or WebP file up to 5 MB to the model, so
  "implement docs/architecture.png" works without attaching the diagram with `@`.

### Changed

- The agent writes better Terraform from the start: reusable modules declare only a minimum provider version, secrets go
  to write-only arguments and ephemeral resources instead of data sources (which store them in state), stateful
  resources get deletion protection and a final snapshot, container images are pinned, collections are not nullable,
  values that differ per environment get no default, old moved blocks stay, and new reusable modules come with
  plan-only tests. The security and database skills no longer suggest secret manager data sources.
### Fixed

- `terrafy rehearse` resolves symlinks in the module path before comparing it with the repository (on macOS `/var` is
  `/private/var`), which made the module look outside the repository.
- `tf_init` says when the lock file has checksums only for this machine's platform, which the interface hid: init
  on a Linux CI runner then fails its checksum check. The result names the `terraform providers lock` command for the
  other platforms.

## [0.2.0] - 2026-12-15

Terrafy now turns a diagram into Terraform, shows what a provider upgrade breaks before it starts, finds drift, opens
pull requests and sets up CI, serves its checks to other agents over MCP and searches the web without a key. A QA run
of every command led to the fixes below.

### Added

- Images in prompts: `@diagram.png` (PNG, JPEG, GIF or WebP up to 5 MB) shows the model the image, so an architecture
  diagram, a whiteboard photo or a console screenshot can become Terraform. Both provider adapters send images (Claude,
  and OpenAI compatible APIs such as GPT, Gemini and DeepSeek V4.1 Flash); a model that refuses an image gets it taken
  out of the conversation with a note. `@path` attachments now also work in `terrafy -p`.
- `terrafy upgrade <provider> [dir] --to <version>` shows what a provider upgrade breaks before anything changes: the code
  is checked against the schemas of the current and the target version, and the arguments the target removed, requires
  or computes, the removed resource types and the deprecations are listed with the provider's upgrade guide from the
  registry; exit code 2 when the code must change. `/upgrade aws 6` has the agent do the upgrade with that list, and
  the check is the `tf_upgrade` tool for the agent and for other agents through `terrafy mcp serve`.
- Commands that take a value (`/model`, `/effort`, `/mode`, `/target`, `/context`, `/gate`, `/theme`, `/sandbox`)
  open a list of the values when typed without one: what each value does, the current one marked, chosen with the
  arrows, a digit or by typing to filter. `/model` lists the models of the providers that have a key with their
  context window and price; `/effort` lists only the levels the current model accepts.
- A main cloud (`/cloud`, `cloud.main`): the cloud Terrafy builds for when a request names none, instead of asking.
- `@` in the input lists the project's files above it, filtered as you type; tab or enter takes one. State files,
  keys and tool caches are never offered.
- Terrafy calls you back while the terminal is in the background: a desktop notification and the bell when a turn of
  more than 15 seconds ends or it waits for your approval or an answer (`ui.notify`: auto, bell, off).
- Web search without a key the way Hermes Agent does it: Parallel, Exa and the newly added Keenable are asked in turn
  instead of in a fixed order, one that refuses rests for three minutes, answers are cached for 20 minutes and
  identical searches running at the same time are sent once. A chosen service with a key falls back to them when a
  search fails.
- `web_fetch` reads pages that refuse direct requests or are rendered by JavaScript through the same free services;
  private addresses never go to them.
- A Web section in `/settings`: the search service, the free services on or off, a SearXNG URL, and keys for Brave
  Search, Tavily and Exa saved like the model keys.

- GitHub through the `gh` CLI: the `github` tool reads the branch and its pull request, checks with the logs of failed
  runs, pull requests and issues; opens pull requests with exactly the named files on a new branch (signed off when the
  repository has a DCO file); comments; and resolves action references to commit SHAs for pinned workflows. Pushing,
  pull requests and comments ask in every mode; it never force pushes or pushes to the default branch. New commands:
  `/pr`, `/review`, `/checks`, `/issue` and `/ci`.
- `terrafy drift`: refresh-only plans in every root module report each object changed outside Terraform with its risk
  and what the next apply would do; exit code 2 on drift. `--issue` keeps one GitHub issue labelled drift up to date
  and closes it when the drift is gone; `docs/examples/terrafy-drift.yml` runs it daily with a read-only OIDC role.
- `terrafy mcp serve`: Terrafy's checks for Claude Code, Cursor, Codex or any MCP client over standard input and
  output: the provider schema of the locked version, registry documentation, validate, the quality gate, offline
  plans with a blast radius, the policy pack and IAM action names. Real applies, state changes and `terraform test`
  are never offered; `--sandbox` and `--cloud` add the emulator and read-only cloud lookups.
- `terrafy policy --fail-on <severity>` exits with code 2 when a finding has at least that severity, as `scan` does.

### Changed

- The model's reasoning shows as one line by default; ctrl+o prints the latest in full (`ui.thinking`: line, full,
  off).
- `/settings` shows one section at a time as tabs, explains the chosen setting and its current value, flips on and
  off settings with enter, opens a list for the others, and searches every section as you type.
- `terrafy plan --json` writes the top-level keys in the style of the nested ones: `create`, `changes`, `move_hints`,
  `output_changes` and so on instead of `Create`, `Changes`, `MoveHints`. Scripts that read the old keys need the new
  names.

### Fixed

- `/effort`, `/mode`, `/target`, `/context`, `/gate` and `/theme` with a value check it against the values their list
  offers and save it like a choice in the list; `/gate bogus` and `/theme bogus` used to report success, and `/effort`
  took levels the model does not accept. The permission mode is for the session in every path, as shift+tab is.
- `/theme auto` takes effect after light or dark, and a theme change restyles the input box.
- A space in the `/settings` search is part of the search; it used to change and save the chosen setting. Web appears
  once in the tab bar.
- `/settings` no longer changes the model while a turn runs, and the explore and goal check models must be
  provider/model with a known provider.
- Choosing cloud in the `/target` list warns about real applies, as `/target cloud` does.
- `/check`, `/map` and `/sandbox status` show their result, not only a one-line summary; `/check` leaves out the
  guidance meant for the agent.
- The last `/goal` check says the rounds are used up instead of "round 9 of 8".
- `/help` aligns its columns; `/compact` says when there is nothing to compact; `/undo` names files it removed.
- At 60 columns the header no longer wraps into the logo and the status line keeps the model.
- After esc interrupts a turn, queued messages wait in the input instead of being sent at once.
- Conversation text wraps between words and keeps its indent.
- The settings search matches every word and skips the links in hints ("settings" found the Anthropic key). A
  cleared value says so and leaves no empty table in `config.toml`; `none` removes a saved API key.
- A command's error shows the whole message instead of a line cut before the reason; a `/sandbox` choice no longer
  echoes the command twice; long lines in `/settings` end in an ellipsis instead of being cut by the terminal.
- Commands that take a module directory say `no such directory` or `not a directory` for a bad path, instead of
  terraform failing to start, an empty `map` or an error about a configuration file below a file.
- `terrafy check` on a directory without Terraform files fails with `no Terraform files in <dir>` instead of reporting
  a passed quality gate.
- `terrafy scan` fails when no scanner could run or `--tools` names an unknown scanner, instead of reporting no
  findings.
- Flag values the commands do not take fail with the values they do take: `scan --format`, `--min-severity` and
  `--fail-on`, `graph --format`, `policy --profile` (`off` too, which would run nothing), `schema --kind` and
  `docs --section`.
- `--effort`, `--context` and `--theme` fail with the values they take instead of starting with a value that is
  ignored.
- A mistyped command such as `terrafy chek` fails with `unknown command "chek"; did you mean check?` instead of
  starting the interface with it as the prompt. Prompts of several words work as before.
- `terrafy sandbox <unknown>` and `/sandbox <unknown>` fail with the valid operations instead of showing the status
  of the emulators.
- `terrafy review` finds the changed modules from any directory of the repository; from a subdirectory it reported
  that no Terraform files changed.
- `terrafy review` reports a module the branch deletes with all its files: the summary says it was deleted and warns
  that every resource and module call it declared at the merge base would be destroyed. It used to be left out.
- A `terrafy:ignore` comment with the policy pack's rule id accepts the same problem from every scanner, as
  docs/policies.md says: `# terrafy:ignore:TFY-AWS-006 <reason>` left Trivy's AVD-AWS-0180 and Checkov's
  CKV_AWS_17 for a public database in the report.
- `terraform_data` and `terraform_remote_state` belong to the provider built into Terraform
  (`terraform.io/builtin/terraform`), not to the old registry provider `hashicorp/terraform`: `terrafy schema` and
  `tf_schema` show their schema, the schema check knows them, and `terrafy docs` links Terraform's pages for them.
- `terrafy check` prints the report without the guidance written for the agent, `terrafy schema` without the note
  that tells the agent not to fetch the schema again, and a suppression in a `terrafy review` summary asks the
  reviewer to check its reason instead of saying "Make sure the user agrees."
- Counts of one are singular: "1 Terraform module, 1 resource" in the workspace map, "1 module", "1 resource" in
  `terrafy policy`, "Stopped after 1 model request" and "after 1 round" for the quality gate and goals.
- The hints for a missing model (in the interface, `terrafy init` and `terrafy doctor`) and for MCP servers
  (`terrafy mcp`) name the configuration file Terrafy reads, also when `TERRAFY_HOME` moves it away from
  `~/.terrafy`.
- The text output of a headless run no longer prints a line of spaces before its summary.
- `terrafy help <unknown>`, `terrafy completion <unknown>` and `terrafy config <unknown>` fail instead of printing
  help with exit code 0, and `version`, `doctor`, `sessions`, `mcp` and the `config` subcommands refuse arguments
  they used to ignore.
- `terrafy review` says what is wrong when it cannot compare (no git repository, no commits, no remote for
  `--base origin/main` or not fetched, an unknown `--base`, no common history) instead of
  `git merge-base origin/main HEAD: exit status 128`.
- The `--mode` help and the documentation call the asking mode `normal`, as errors and the interface do; `default`
  still works.
- `terrafy docs` and `tf_docs` for a type whose prefix names no provider say that no such type exists instead of
  `not found in the registry: /v2/providers/hashicorp/not?include=provider-versions`.
- `terrafy check --help` names the exit codes: 0 when the gate passed, 2 when something must be fixed, 1 on an error.
- A secret in the code (the unsuppressible TFY-GEN rules) can no longer be accepted through the id another scanner
  gave the same finding; a `terrafy:ignore` comment with a trivy or checkov id used to drop the whole merged group.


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

[Unreleased]: https://github.com/SomnaiseResearch/terrafy/compare/v0.5.0...HEAD
[0.5.0]: https://github.com/SomnaiseResearch/terrafy/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/SomnaiseResearch/terrafy/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/SomnaiseResearch/terrafy/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/SomnaiseResearch/terrafy/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/SomnaiseResearch/terrafy/releases/tag/v0.1.0
