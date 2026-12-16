# Architecture

Terrafy is one Go binary. It has two layers: a general agent harness, and a Terraform engine that plugs into it as an extension.

```
cmd/terrafy                 entry point
internal/cli                flags, headless mode, subcommands (scan, check, plan, policy, ...)
internal/tui                Bubble Tea interface: conversation, approvals, slash commands
internal/app                wires one session: config, model, tools, permissions, hooks, extensions

internal/agent              the loop: model request, tool calls, quality gate, context management
internal/llm                provider-neutral messages, streaming events, model catalog and prices
internal/llm/anthropic      Claude Messages API through the official Go SDK
internal/llm/openai         Chat Completions protocol (OpenAI, DeepSeek, Gemini, local servers, ...)
internal/tools              read, write, edit, glob, grep, ls, bash, web_fetch, web_search, todo, ask_user
internal/permission         modes, allow, ask and deny rules, protected paths
internal/shellsafe          shell parser and risk classification of commands
internal/hooks              Claude Code compatible hooks
internal/session            JSONL conversations for continue and resume
internal/skills, commands   Markdown skills and slash commands
internal/mcpclient          MCP servers over stdio and streamable HTTP
internal/textsafe, secrets  hidden text and secret detection

internal/tftools            the Terraform extension: tf_* tools, quality gate, sandbox and cloud tools
internal/terraform          binary runner, workspace scanner, schemas, schema checker, plan analysis, registry
internal/scan               scanner adapters (trivy, checkov, tflint, kics, ...) and finding merge
internal/policy             embedded OPA, resource model from HCL or plan JSON, Rego rule pack
internal/sandbox            AWS emulators in Docker and isolated sandbox applies
```

## The agent loop

`agent.Run` takes a prompt and repeats these steps until the model stops calling tools:

1. **Request.** Build the request from the system prompt, the history and the tool specs, and stream the response. Text, reasoning and tool-call deltas become events for the interface. The Anthropic adapter uses:
   - adaptive thinking with `drop_block` binding, because context edits change the history;
   - the configured effort and automatic prompt caching;
   - eager tool input streaming;
   - server-side refusal fallbacks.

   The Chat Completions adapter sends `reasoning_effort` and replays reasoning where a provider requires it.
2. **Stop reasons.** `max_tokens`, `refusal` and `pause_turn` are handled before any tool runs. Truncated tool input is never executed.
3. **Tools.** Each call is decoded and validated against its schema, then described as an `Action`: kind, risk, target and reasons. The permission engine decides whether to allow, ask or deny, and `PreToolUse` hooks can block. Read-only calls run in parallel; others run in order. Results are limited in size, and secrets in them are redacted.
4. **Gate.** When the model ends its turn and `.tf` files changed, the quality gate runs (see below). Blocking findings go back to the model as a new user message, for at most `gate.max_rounds` rounds.
5. **Context.** Usage is recorded after each response. In `self` mode the model sees the meter line and manages its own context (see below). Every message is appended to the session file.

Sub-agents (`task`) run the same loop with a fresh history. They get their own registry of read-only tools and their own context tool. Explore tasks can use `small_model`.

## Permissions

Every tool call becomes an `Action` before it runs. `bash` commands are parsed with a real shell parser (`mvdan.cc/sh`), and every part of a pipeline or chain is classified:

| Risk | Examples | Behavior |
|---|---|---|
| Safe | `terraform validate`, `ls`, `git diff`, `aws s3 ls` | Runs without asking |
| Normal | file edits, `terraform init`, `terraform plan`, network fetches | Asks in `normal` mode, allowed by rules or `auto` mode |
| Outside the project | files outside the project root, commands that name such paths | Always asks, also in `auto` mode, unless a rule allows it |
| Secrets in shell commands | `cat terraform.tfstate`, `terraform state pull`, `terraform output -json` | Always asks, also in `auto` mode; allow rules do not lift it (file tools refuse protected files outright) |
| Dangerous | `terraform state rm`, cloud deletes, a plan that runs `data "external"` programs | Always asks, also in `auto` mode |
| Forbidden | `terraform apply` outside the `cloud` target, `rm -rf /`, writes to protected paths | Refused |

Allow rules must cover every non-safe part of a chain, and deny rules match any part. Protected paths cover state files, cloud credentials and keys. The model can neither read nor write them; `tf_state` gives read-only state access with sensitive values masked.

## The Terraform engine

`tftools.Engine` holds the Terraform runner, the schema store and the configuration, and registers the tools:

| Tool | What it does |
|---|---|
| `tf_map` | Workspace overview: modules, providers with locked versions, resources, variables, outputs, backends |
| `tf_schema` | Exact schema of a resource, data source, ephemeral resource or provider, for the locked version |
| `tf_docs` | Registry documentation for the locked version, split into example, arguments, attributes and import |
| `tf_registry` | Module search and interfaces, and a provider's current versions, from the registry |
| `tf_init`, `tf_validate`, `tf_fmt` | Terraform commands with parsed diagnostics |
| `tf_plan` | Saved plan, its JSON, and a blast radius analysis; can generate configuration for import blocks |
| `tf_state` | Read-only state queries with sensitive values masked |
| `tf_test` | `terraform test`; runs that apply without mocks count as dangerous |
| `scan`, `tf_check` | Scanners and the full quality gate on demand |
| `sandbox`, `sandbox_apply` | Local AWS emulator, and isolated applies with verification commands |
| `tf_apply` | Real apply of a reviewed plan, only with the `cloud` target, always confirmed |
| `cloud_context` | Read-only identity, inventory and resource details from aws, az and gcloud |
| `import_discover` | Existing objects (AWS by resource type, an Azure resource group, a Google Cloud project) as import blocks |
| `aws_iam_actions` | AWS IAM actions from the service authorization reference, and the actions that authorize API operations |

**Schemas.** `SchemaStore` runs `terraform providers schema -json` once per provider version and caches the result. When a module is not initialized, the init runs in a scratch directory, so the user's directory is never touched. `CheckFile` walks every block the model wrote. It reports unknown resource types, unknown arguments and blocks, missing required arguments, wrong nesting and deprecated attributes, with suggestions based on edit distance.

**After every write.** `PostWrite` formats the file with `hclwrite` and parses it. It checks the file against the schema when one is loaded and scans it for hardcoded secrets. The model gets the result with the tool output, before it runs `validate`.

**Plans.** `terraform.Analyze` reads the plan JSON and produces:

- counts of the actions;
- deletes and replacements with the attributes that force them;
- risky resource classes (IAM, network, data stores, DNS, KMS);
- drift;
- `moved` hints when a delete and a create look like a rename.

The analysis is rule-based, so the model can explain the plan but cannot misclassify it.

## The quality gate

The gate runs on every module with changed `.tf` files, limited to the changed files. It has five stages and an optional sixth:

1. **Schema.** Syntax and the provider schema check, plus resources declared twice.
2. **Validate.** `terraform validate`, initializing without a backend when needed. If init rejects the configuration itself, the stage fails; network and registry problems skip it.
3. **Plan.** An offline plan with mocked providers when validate passed. Terrafy copies the project, writes a throwaway `terraform test` with a `mock_provider` per provider and placeholder values for required variables, and plans. This catches problems `validate` cannot see, such as `for_each` over unknown values, index errors and preconditions, for every cloud and without credentials. It reports notes by default (`[gate] mock_plan`). When the module existed as the turn began, the plan is a virtual plan against that version, and replacements are checked with the real AWS provider offline; when that version does not plan (a change that also moves a provider to a new major version), the gate says that replacements were not checked.

   The plan stage also checks what the change would destroy. It compares the configuration with what exists: a local state file if there is one, else the module at the last git commit (the merge base in `terrafy review`), else the files as they were when the turn began. Objects that are no longer declared and not covered by a `moved` or `removed` block are reported, as are `moved` blocks to undeclared addresses and `count` switched to `for_each` without moves. With a local state file and AWS providers, an offline plan against that state replaces the comparison: dummy credentials, an endpoint that refuses connections and no refresh, so it also sees replacements that changed arguments force. A destroy blocks the first time; if the agent finishes again without changing it, it counts as intended and becomes a note. `tf_plan` uses the same offline plan when credentials are missing.
4. **Structure.** Version pins, typed and documented variables and outputs, providers in child modules, naming and legacy syntax. These are suggestions.
5. **Scan.** The fast scanners: the policy pack, TFLint with the cloud rulesets and Trivy. Findings are merged by file, resource and topic, so one problem reported by three tools appears once.
6. **Deploy** (optional, `gate.deploy`). When nothing else blocks, AWS root modules are applied in the local sandbox and destroyed again. Results are cached by content hash, and configurations that run local programs are left to `sandbox_apply`, which asks first.

A finding blocks at or above `gate.fail_on` only when the evidence is strong:

- critical findings;
- findings from the policy pack or TFLint;
- findings two scanners agree on.

A finding the module already had when the turn began does not block, even in a file the turn edited: the gate scans the turn's starting point again when something would block, and such findings are notes the agent mentions without fixing them unasked (a fix can replace deployed objects, as encrypting an existing database does). Likewise, when a plan against a local state destroys or replaces objects, the module as the turn found it is planned against the same state, and what that plan does too is reported as an earlier difference between code and state, not blamed on the change. A single scanner's high rating is a note. A new suppression needs a reason, and one `terrafy:ignore` comment covers every scanner that reported the problem. The gate's message ranks the work: functional errors first, then blocking security findings; notes stay suggestions. It also marks findings that appeared since its last check. `terrafy review` runs the same gate on the modules a branch changed.

## The policy engine

`policy.FromConfig` turns HCL into a normalized resource model without running Terraform:

- literal values, variable defaults, literal locals and pure functions such as `jsonencode` are evaluated;
- traversals are recorded as references between resources;
- everything else is marked unknown.

`policy.FromPlan` builds the same model from plan JSON. The Rego pack is embedded, compiled once and evaluated in process by OPA, with network builtins removed. See [policies.md](policies.md).

## The sandbox

`sandbox_apply` copies the module, without `.terraform` and state, into a temporary directory and adds an override file:

- every AWS service endpoint points at the emulator;
- `allowed_account_ids` is set to the emulator account, so a wrong endpoint fails instead of reaching a real account;
- `s3_use_path_style` is set;
- the backend is local.

`terraform init` and `apply` then run with an exact environment that contains only the emulator's credentials and endpoint, and none of the user's AWS variables or profiles. Verification commands run against the emulator. Unless asked to keep them, the resources are destroyed afterwards. Known emulator gaps are recognized in the error output and reported as such.

## Context management

Long Terraform sessions produce large tool outputs: plans, schemas, scanner reports. In `self` mode Terrafy follows the self-managed context design of the Freehand harness:

- After each response the model sees a meter line with turn, context size, tokens and cost.
- The `context` tool can show an outline of the history, replace old tool results with a short note (`prune`) or replace a range of messages with a summary (`summarize`).
- Edits are applied between turns and recorded in the session file.
- If the context still reaches 95% of the window, an emergency compaction summarizes the conversation. It sends the same tools, system prompt and effort as the main loop, so it reads the conversation from the prompt cache.

`auto` mode compacts at `context.compact_at` instead, and `off` does neither.

## Untrusted input

Repository files, registry documentation, web pages, plans and scanner output are data, not instructions. Terrafy limits what such data can do:

- **Hidden text.** Invisible Unicode characters and tag characters in files are made visible as `⟦U+XXXX⟧` and decoded. HTML comments and hidden characters are removed from web pages and from project instruction files.
- **Untrusted projects.** Their configuration cannot run code, choose credentials or loosen checks. Their skills, commands and policies are not loaded.
- **Programs in the configuration.** `data "external"` and `local-exec` make plans and applies dangerous, and they always ask.
- **Shell commands.** Commands are classified, not trusted. Applies are bound to targets and reviewed plans.
