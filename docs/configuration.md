# Configuration

Terrafy reads TOML files in layers. Later layers override earlier ones; list settings such as `permissions.allow` accumulate.

| Layer | Path | Notes |
|---|---|---|
| Defaults | built in | `terrafy config show` prints the merged result |
| User | `~/.terrafy/config.toml` | `TERRAFY_HOME` moves `~/.terrafy` |
| Project | `.terrafy/config.toml` | Commit it to share settings with your team |
| Local project | `.terrafy/config.local.toml` | For personal overrides; keep it out of version control |
| Environment | `TERRAFY_*` variables | See [below](#environment-variables) |
| Flags | `terrafy --help` | For one session |

`terrafy config path` prints the paths. `terrafy config show` prints the effective configuration and lists the project settings that were ignored.


Every setting below can also be changed inside Terrafy with `/settings`: the panel shows the current values, changes them with enter or the arrow keys, applies them to the running session and saves them to `~/.terrafy/config.toml` (comments in that file are not kept). API keys entered there or at the first start go to `~/.terrafy/credentials.toml`, readable only by you and protected from the agent. The `cloud` target is never saved: real applies need you to choose it in each session.
## Trust

Some settings can run code or redirect credentials:

- `hooks` and `mcp_servers` start programs;
- `providers` can point the API key at another server;
- `permissions.allow` loosens approvals;
- `terraform.binary` replaces Terraform;
- `target = "cloud"` unlocks real applies;
- `cloud.*` profiles and projects select accounts;
- `policy.dirs` loads policy code.

Terrafy reads these settings from a project file only after you trust the project. To trust it, run `terrafy config trust` in the project or pass `--trust`. Until then, the project file may only make Terrafy stricter:

- `permissions.mode = "plan"`, extra `deny` and `ask` rules;
- a stricter `gate`, or a higher `policy.profile`;
- `enabled = false` for a cloud.

It can never switch the quality gate or the policy engine off, disable scanners or relax `gate.fail_on`. Skills, slash commands and policies from the project load only for trusted projects too.

## Top level

| Key | Default | Meaning |
|---|---|---|
| `model` | none | Main model as `provider/model`, e.g. `anthropic/claude-opus-5-5`, `openrouter/qwen/qwen3-coder` or `ollama/<name>`. There is no default model: the interface asks on first start, from the models your keys and local servers offer, and saves the choice here; `terrafy -p` and the other commands need this key or `--model`. `terrafy models` lists what is available. |
| `small_model` | none | Cheaper model for explore sub-agents. Reviews and the main conversation always use `model`. |
| `goal_model` | none | A second model that judges `/goal` and `--goal` from a plain transcript of the session, so the check does not grade its own work. Without it the main model checks, with its prompt cache. |
| `effort` | `high` | Reasoning effort: `low`, `medium`, `high`, `xhigh` or `max`, clamped to what the model supports |
| `max_turns` | `200` | Model requests per prompt before Terrafy stops |
| `max_output_tokens` | `64000` | Cap for one model response (lowered to the model's maximum) |
| `target` | `sandbox` | `sandbox` (applies only to the local emulator), `cloud` (real applies, each confirmed) or `none` (plan only) |

## `[providers.<id>]`

Built-in providers are `anthropic`, `openai`, `deepseek`, `openrouter`, `gemini`, `mistral`, `groq`, `xai`, `together`, `fireworks`, `cerebras`, `moonshot`, `zai`, `qwen` (Alibaba Cloud Model Studio), `minimax`, `huggingface`, `deepinfra`, `sambanova`, `vercel` (AI Gateway), `nvidia`, `ollama`, `lmstudio` and `vllm`. They work with their usual environment variable, for example `ANTHROPIC_API_KEY`, `OPENROUTER_API_KEY`, `HF_TOKEN`, `DASHSCOPE_API_KEY` or `AI_GATEWAY_API_KEY`. Models the provider lists bring their context window and price into Terrafy, so a model this build does not know still gets the right limits. Anthropic also accepts `ANTHROPIC_AUTH_TOKEN` and profiles created with `ant auth login`. Add a section only to change a provider or to add a new one:

```toml
[providers.corp]
type = "openai"                       # "anthropic" or "openai" (Chat Completions)
base_url = "https://llm.example.com/v1"
api_key_env = "CORP_LLM_KEY"
models = ["corp-coder-large"]
```

| Key | Meaning |
|---|---|
| `type` | Wire protocol: `anthropic` or `openai` |
| `base_url` | API endpoint |
| `api_key_env` | Environment variable that holds the key (preferred) |
| `api_key` | Literal key. Avoid it: keys in files leak. |
| `headers` | Extra headers for every request |
| `models` | Model IDs offered in `/model` |
| `max_tokens_field` | `max_tokens` or `max_completion_tokens` (OpenAI protocol) |
| `reasoning_effort` | Send `reasoning_effort` (OpenAI protocol) |
| `replay_reasoning` | Send reasoning back on assistant turns. DeepSeek's thinking mode requires it. |
| `fallbacks` | Server-side refusal fallbacks (Anthropic protocol; on by default where supported) |

## `[models."provider/model"]`

Corrects or adds metadata for a model, for example a local model:

```toml
[models."ollama/qwen3-coder:30b"]
context_window = 262144
max_output = 32768
input_price = 0
output_price = 0
reasoning = true
```

The keys are `context_window`, `max_output`, `input_price`, `output_price`, `cache_read_price` and `cache_write_price` (prices in USD per million tokens), and `reasoning`.

## `[permissions]`

| Key | Default | Meaning |
|---|---|---|
| `mode` | `normal` | `normal` (or `default`), `accept-edits`, `plan` or `auto`; see the README |
| `allow` | none | Rules that run without asking |
| `ask` | none | Rules that always ask, also in `auto` mode |
| `deny` | none | Rules that are refused |
| `protected_paths` | state files, cloud credentials, keys, `.env` | Glob patterns that file tools never read or write (also through a symlink) and that searches skip. A shell command that names such a file needs approval in every mode, and allow rules do not lift that. Use `tf_state` for read-only state inspection. |
| `terraform_guard` | `auto` | Every `terraform`, `tofu` and `terragrunt` that a shell command starts, also from a script, a Makefile or an interpreter, is checked before it runs: `apply` and `destroy` are refused outside the `cloud` target, commands that change state ask. `off` turns it off; an untrusted project cannot. Not on Windows. |
| `shell_sandbox` | `auto` | On macOS, shell commands run in `sandbox-exec`, which refuses to read or write state files and private keys however a command builds the path. Command lines that run `terraform`, `tofu`, `terragrunt`, `git` or `ssh` are not confined when everything else in them only reads the files it names (no scripts, no variables); cloud CLI credentials and `.env` files stay readable for the programs that need them. `off` turns it off; an untrusted project cannot. |

A rule is a tool name with an optional pattern: `bash(terraform plan*)`, `edit(modules/**)`, `tf_plan`, `web_fetch(registry.terraform.io*)`; Claude Code's `Bash(npm run test:*)` form works too. Deny rules come first, then ask rules, then allow rules. For `bash`, a chained command (`cd x && terraform plan`) is allowed only when every part is read-only or covered by an allow rule, and a deny or ask rule matches any part. A file rule allows an action only when every path matches, the target of a symlink included, and a deny rule for `read` also keeps searches out of the files it covers. Dangerous commands such as `terraform apply`, `state rm`, deleting cloud resources or `rm -rf` always ask, whatever the allow rules say; some are refused outright. "Allow for this session" in the approval prompt adds a rule for the command with its subcommand and first arguments (`terraform -chdir=infra init*`), and for a command that reaches outside the project, for that exact command.

Shell commands are checked by their text, including the code they run (`bash -c`, `eval`, `ssh host '...'`, `find -exec`, `xargs`, and programs behind wrappers such as `sudo`, `env` or `timeout`). A command whose name is computed at run time, or a line that does not parse, always asks. Their arguments are checked with quotes removed, every word of the command (so script code such as `python3 -c "open('terraform.tfstate')"` counts), globs and brace lists, `$HOME` and `$PWD`, paths relative to the directories the command changes to, and symlink targets. Commands that print secrets (`terraform state pull`, `terraform show`, `terraform output -json`), print the environment (`printenv`, a bare `env`, `jq env`) or use a variable whose name marks a secret (`$GITHUB_TOKEN`, `$AWS_SECRET_ACCESS_KEY`) ask as well, `sed` and `awk` count as read-only only when their scripts cannot run commands or write files, and lines from protected files are removed from the output of recursive searches. This is a static check: a script can still build a path at run time. On macOS the shell sandbox (`shell_sandbox`) is the second line: there such a script cannot read state files or private keys either.

Reaching outside the project always asks too, in every mode: file tools on paths outside it, and commands that name an existing file or directory outside it (`grep -r x ~/other-project`, `ls /tmp`). Terrafy's own saved plans and sandbox copies count as inside, and so do scratch files directly in `/tmp` or `/var/tmp` (a log or a plan file); listing or searching those directories, or paths deeper inside them, does not. An allow rule, or "allow for this session" in the approval prompt, lifts it. `docker exec`, `docker cp` and `docker attach` count as dangerous: they reach into a running container that may belong to another project. In headless runs nobody can approve, so such actions are refused with a note to work with the project's files.

## `[terraform]`

| Key | Default | Meaning |
|---|---|---|
| `binary` | detected | `terraform`, `tofu` or a path |
| `plugin_cache_dir` | `~/.terrafy/cache/plugins` | Shared provider cache, so providers download once |
| `auto_format` | `true` | Format every `.tf` file the agent writes |
| `timeout` | `15m` | Limit for one Terraform command |
| `install` | `auto` | When the installed Terraform does not meet the project's `.terraform-version` or the `required_version` of its modules, or none is installed, use a matching release from `~/.terrafy/cache/terraform` or download the newest that fits from releases.hashicorp.com, with its checksum and HashiCorp's signature verified. `off` uses what is installed. A `binary` set here is always used as it is. |

## `[standards]`

Rules of the team that the quality gate enforces, and that the agent reads before it writes code. Put them in the project's `.terrafy/config.toml` so everyone works by the same rules.

| Key | Default | Meaning |
|---|---|---|
| `required_tags` | none | Tag keys every resource that takes tags carries (labels on Google Cloud), for example `["Name", "Environment", "Project", "ManagedBy"]`. Tags set through the AWS provider's `default_tags` or the Google provider's `default_labels` count, in a child module those that every root module calling it sets. Which resources take tags comes from the provider schema; tags that are not known statically, such as `var.tags`, are not judged. |
| `allowed_regions` | none | Regions (AWS, Google Cloud, zones included) and locations (Azure, `West Europe` and `westeurope` alike) that providers and resources may use. |
| `require_cmk` | false | AWS data stores need a customer managed KMS key: `kms_key_id` and its kin on databases, queues, topics, volumes, file systems, log groups, secrets, streams and repositories, `server_side_encryption.kms_key_arn` on DynamoDB tables, and for buckets an `aws_s3_bucket_server_side_encryption_configuration` that references the bucket with `kms_master_key_id`. Keys that are not known statically are not judged. |
| `allowed_module_sources` | none | Glob patterns of the module sources calls may use, for example `["app.terraform.io/acme/*", "git::https://github.com/acme/*"]`; `*` matches slashes too. Local modules are always allowed. |
| `protected` | none | Environments Terrafy never applies: root module directories (`envs/prod`) or a workspace of one as `dir:workspace` (`infra:prod`, `*:prod` for every root module). `tf_apply` refuses them; the agent plans them and hands the plan to the team's pipeline. |

## `[gate]`

The quality gate runs before the agent finishes a turn that changed `.tf` files.

| Key | Default | Meaning |
|---|---|---|
| `enabled` | `true` | Run the gate |
| `max_rounds` | `3` | How often the gate may send the agent back. Research found that repair loops stop improving after about three rounds. |
| `validate` | `true` | Run `terraform validate` |
| `lint` | `true` | Run TFLint when installed |
| `security` | `true` | Run the policy pack and installed scanners |
| `fail_on` | `high` | Lowest severity that blocks: `critical`, `high`, `medium` or `low` |
| `scanners` | `policy`, `tflint`, `trivy` | Scanners that run in the gate. The gate runs after every turn that changed `.tf` files, so it uses fast ones; add `checkov` or `kics` for more coverage at the cost of time. `/scan` and `terrafy scan` always use every installed scanner. |
| `scan_timeout` | `90s` | Limit for one scanner run inside the gate |
| `mock_plan` | `note` | After validate, plan changed modules offline with mocked providers (no credentials, any cloud): `note` reports problems, `block` makes them blocking, `off` skips the stage |
| `deploy` | `off` | Last stage, only when nothing else blocks: apply changed AWS root modules in the local sandbox (Docker) and destroy them again. It catches what only an apply shows, such as a FIFO queue name without `.fifo`. `note` reports failures, `block` makes them blocking. Configurations that run local programs (`local-exec`, `external`) are never deployed automatically; results are cached per content. Only user configuration can turn it on. |
| `deploy_timeout` | `5m` | Limit for one sandbox deployment inside the gate |

## `[scanners]`

| Key | Default | Meaning |
|---|---|---|
| `enabled` | all installed | Limit scanning to these tools: `policy`, `trivy`, `checkov`, `tflint`, `kics`, `tfsec`, `terrascan` |
| `disabled` | none | Remove tools. `tfsec` and `terrascan` are off by default: tfsec is part of Trivy now, and terrascan is archived. |
| `min_severity` | `low` | Hide findings below this severity in reports |
| `timeout` | `2m` | Limit for one scanner run |

## `[cost]`

| Key | Default | Meaning |
|---|---|---|
| `infracost` | `auto` | Price plans with [Infracost](https://www.infracost.io) when the `infracost` binary is installed and has an API key (`INFRACOST_API_KEY` or `infracost auth login`); `off` never runs it. `tf_plan`, `terrafy plan` and the plan card then show the monthly cost change and the largest changes. Infracost sends resource types and attributes to its pricing API, so a project file can only turn it off. With Infracost, the quality gate also prices each change of the turn (Infracost reads the module as the turn found it and as it is now; a new module is priced whole) and passes the monthly cost change on to the agent. |
| `max_monthly_increase` | none | How much one change may raise a module's monthly cost, in the currency Infracost reports (USD unless configured). Over it the gate blocks the change and `tf_apply` refuses the plan. |
| `max_monthly_total` | none | What a module may cost per month after a change; checked like `max_monthly_increase`. A project file that is not trusted may set or lower both limits, never raise or remove them. |

## `[policy]`

| Key | Default | Meaning |
|---|---|---|
| `profile` | `baseline` | `baseline`, `cis` or `off`; see [policies.md](policies.md) |
| `dirs` | none | Directories with your own `.rego` files. `~/.terrafy/policies` is always loaded when it exists. |
| `iam_actions` | `auto` | Check IAM action names against the AWS service reference (TFY-AWS-024; fetched per service, cached for a day, skipped offline). `off` never fetches it. |

## `[sandbox]`

| Key | Default | Meaning |
|---|---|---|
| `engine` | `auto` | `floci`, `aws-emulator`, `moto` or `localstack`. `auto` picks Floci. An emulator that is already running is reused. |
| `image` | engine default | Container image override |
| `port` | engine default | Host port of the emulator |
| `endpoint` | none | Use an emulator that is already running at this URL |

## `[cloud]`

| Key | Default | Meaning |
|---|---|---|
| `main` | `auto` | The cloud to build for when a request names none: `aws`, `azure` or `gcp`. With `auto`, Terrafy takes the cloud from the request or the workspace and asks when neither names one. `/cloud` and `/settings` set it. |

## `[cloud.aws]`, `[cloud.azure]`, `[cloud.gcp]`

Settings for the read-only `cloud_context` tool. It uses your existing CLI login.

| Key | Default | Meaning |
|---|---|---|
| `enabled` | `true` | `false` keeps the agent out of this cloud |
| `profile`, `region` (AWS) | CLI default | AWS profile and region |
| `subscription` (Azure) | CLI default | Subscription ID or name |
| `project`, `region` (GCP) | none | Project used when the agent names none |

Use a read-only identity for this: the tool only reads, but your credentials are what it reads with.

## `[context]`

| Key | Default | Meaning |
|---|---|---|
| `management` | `self` | `self` gives the model a meter line and the `context` tool to prune and summarize its own history; emergency compaction is the fallback. `auto` compacts at `compact_at`. `off` does neither. |
| `project_files` | `TERRAFY.md`, `AGENTS.md`, `CLAUDE.md` | Instruction files read from the project root |
| `map_budget` | `12000` | Bytes of the workspace map in the system prompt |
| `compact_at` | `0.8` | Share of the context window that triggers compaction in `auto` mode |
| `tool_output_limit` | `30000` | Maximum characters of one tool result |
| `tools` | `auto` | Which tools the model is offered: `auto` gives a model whose context window is below 48,000 tokens the core tools (reading, editing, the shell, schema, validate, plan, check, state) and `tool_search`, which loads others when needed; the schemas of all tools take about 9,000 tokens. `all` offers every tool, `core` always only the core ones. |

## `[web]`

| Key | Default | Meaning |
|---|---|---|
| `search` | `auto` | Where `web_search` asks: `auto`, or one service (`brave`, `tavily`, `exa`, `searxng`, `parallel`, `exa-free`, `keenable`, `duckduckgo`). `auto` asks the services with a key first, then SearXNG, then the free services in turn, DuckDuckGo last; a service that fails or hits its limit hands over to the next. A chosen service that needs a key falls back to the free services when a search fails. |
| `free` | `true` | Use the services that need no key: Parallel, Exa and Keenable through their MCP servers, asked in turn, DuckDuckGo last. `false` leaves only services with a key and SearXNG. |
| `searx_url` | none | Base URL of a SearXNG instance with JSON output |

Without any key, search works out of the box, the way Hermes Agent does it: Parallel, Exa and Keenable offer search to agents for free, and Terrafy asks them in turn, so that no single free tier carries all the load. One that refuses or limits a request hands over to the next and is asked last for three minutes. Answers are cached for 20 minutes, and identical searches that run at the same time (sub-agents often search alike) are sent once. The queries go to those services; they carry no identifier of the user.

`web_fetch` reads pages directly. When a page refuses the direct request, fails or comes back almost empty (pages that JavaScript renders), the same free services read it instead, unless `free = false`. Addresses on the local or private network never go to them.

Keys for Brave Search, Tavily and Exa raise the limits. Set them in `/settings` under Web (saved in `~/.terrafy/credentials.toml`, readable only by you) or as `BRAVE_API_KEY`, `TAVILY_API_KEY` and `EXA_API_KEY`; the environment wins.

## `[ui]`

| Key | Default | Meaning |
|---|---|---|
| `theme` | `auto` | `auto`, `dark` or `light` |
| `thinking` | `line` | How model reasoning shows: `line` (its first line; ctrl+o prints the latest in full), `full` or `off` |
| `show_thinking` | `true` | The older switch: `false` hides reasoning unless `thinking` is set |
| `notify` | `auto` | While the terminal is in the background, when a turn of more than 15 seconds ends or Terrafy waits for an answer: `auto` (a desktop notification through OSC 9 and the bell), `bell` or `off` |

## `[hooks]`

Hooks use the Claude Code format: an event name, a tool-name matcher and commands. The command receives the event as JSON on stdin. Exit code 2 blocks the action and sends stderr to the model.

```toml
[[hooks.PreToolUse]]
matcher = "bash"
hooks = [{ type = "command", command = "~/.terrafy/hooks/no-prod.sh", timeout = 10 }]

[[hooks.PostToolUse]]
matcher = "write|edit"
hooks = [{ type = "command", command = "tflint --chdir \"$TERRAFY_PROJECT_DIR\"" }]
```

The events are `SessionStart`, `UserPromptSubmit`, `PreToolUse`, `PostToolUse` and `Stop`; they also run for sub-agents. `TERRAFY_PROJECT_DIR` and `CLAUDE_PROJECT_DIR` hold the project root.

A `PreToolUse` hook can answer with `permissionDecision` `allow`, `ask` or `deny`. When several hooks answer, deny wins over ask and ask over allow. An `allow` replaces the approval question only: refused actions stay refused (deny rules, plan mode, `terraform apply` outside the cloud target, protected files for file tools), and commands that would show secrets still ask the user. An `ask` makes the user decide, also in `auto` mode; in headless runs that means the action does not run. `{"continue": false}` ends the turn, and for a `Stop` hook lets the agent stop. What a `SessionStart` hook prints goes to the model as context. A hook that times out (60 seconds by default) is stopped with everything it started, and only the first megabyte of its output is read.

## `[mcp_servers.<name>]`

```toml
[mcp_servers.terraform]
command = "docker"
args = ["run", "-i", "--rm", "hashicorp/terraform-mcp-server"]

[mcp_servers.internal-docs]
type = "http"
url = "https://mcp.example.com/mcp"
headers = { Authorization = "Bearer ${DOCS_TOKEN}" }
```

The keys are `type` (`stdio` or `http`), `command`, `args`, `env`, `url`, `headers`, `disabled` and `timeout` (seconds for one tool call, 300 by default). Tools appear to the model as `mcp__<server>__<tool>`. `terrafy mcp` tests the connections.

MCP tools ask before they run until a rule allows them (`allow = ["mcp__terraform__*"]`, or "allow for this session"): a server's own claim that a tool only reads is not proof. Plan mode refuses tools the server does not mark read-only. Descriptions and results reach the model with hidden characters made visible, as files and web pages do.

## Environment variables

| Variable | Overrides |
|---|---|
| `TERRAFY_HOME` | the `~/.terrafy` directory |
| `TERRAFY_MODEL`, `TERRAFY_SMALL_MODEL`, `TERRAFY_GOAL_MODEL` | `model`, `small_model`, `goal_model` |
| `TERRAFY_EFFORT` | `effort` |
| `TERRAFY_MODE` | `permissions.mode` |
| `TERRAFY_TARGET` | `target` |
| `TERRAFY_THEME` | `ui.theme` (`dark` or `light` also skips the terminal color query) |
| `TERRAFY_TERRAFORM_BINARY` | `terraform.binary` |
| `TERRAFY_TUI_LOG` | file for interface debug logs (never contains environment values) |

## Files Terrafy uses

| Path | Content |
|---|---|
| `~/.terrafy/config.toml` | User configuration |
| `~/.terrafy/sessions/` | Conversations as JSONL, per project, for `-c` and `-r` |
| `~/.terrafy/cache/` | Provider schemas, registry docs, plugin cache |
| `~/.terrafy/skills/`, `commands/`, `policies/` | Your skills, slash commands and Rego policies |
| `~/.terrafy/trust.json` | Trusted projects |
| `TERRAFY.md` | Project instructions (`/init` writes a first version) |
