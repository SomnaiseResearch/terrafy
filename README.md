# Terra

**A Terraform coding agent for the terminal.** Terra reads your provider lock file, checks installed schemas, stages a patch and uses real Terraform diagnostics to repair it. Review the change before anything is saved.

Internal preview 0.1.0 · Somnaise Research · macOS Apple Silicon bundle · Go source for macOS and Linux

## Try a migration in one minute

Unpack the archive and keep its directory together. In Terminal, change into the extracted directory and run the following commands. The example uses Terraform's built-in provider. No account or model is required.

```sh
./terra integrity
./terra -C examples/hello
```

Inside Terra, try this sequence.

```text
/inspect
/rename terraform_data.service edge
/impact
/verify
/review test
/diff
/discard
/exit
```

Terra changes the declaration and its caller in memory and adds a `moved` block. Terraform checks a disposable copy. The two example tests check the service name and rejection of an unknown environment. Use `/save` to review and write a proposal. A model cannot call `/save`.

## Connect a model

Use an environment variable supplied by your secret manager. Run `./terra doctor` to see which integrations are configured. Credentials are never required for local static analysis.

| Setup | Environment |
| --- | --- |
| OpenAI | `OPENAI_API_KEY`, default model `gpt-5.4-mini` |
| DeepSeek | `DEEPSEEK_API_KEY`, default model `deepseek-flash` |
| Anthropic | `ANTHROPIC_API_KEY`, default model `claude-sonnet-4-6` |
| Local model or gateway | `TERRA_BASE_URL` including the API prefix, `TERRA_MODEL` and optionally `TERRA_API_KEY` |
| Web search | Optional `BRAVE_API_KEY` |
| Cloud context | Optional authenticated `aws`, `az` or `gcloud` CLI |

Choose `-provider deepseek`, `-provider openai`, `-provider anthropic` or `-provider compatible`. Use `TERRA_PROVIDER` for a persistent preference or `/model PROVIDER [MODEL]` to switch and clear history during a session. Automatic selection prefers a custom endpoint, followed by OpenAI, DeepSeek and Anthropic. Terra sends a custom endpoint only its dedicated key. Set `TERRA_MODEL` or use `-model` to override the selected model. Custom servers use Chat Completions with native tool calls by default. Set `TERRA_API_FORMAT=anthropic` to use the Messages protocol. Each endpoint should include any API prefix, such as `/v1`. HTTP is allowed on loopback only. Model weights and cloud accounts are separate from the bundle.

```sh
# Example for an existing local server
export TERRA_BASE_URL=http://127.0.0.1:8080/v1
export TERRA_MODEL=my-tool-calling-model
./terra -C ./examples/hello
```

Try asking Terra to add a staging environment test, preserve the current interface and verify the change. Use `/edit` followed by your request when a material change is required. Press Tab for a unique slash command and use arrow keys for session history. `/clear` resets the conversation and keeps the proposal.

## Work on application code

Open an application root with `./terra -C /path/to/project`. Ask the agent to trace a bug, add a failing test, fix the implementation and rerun that test. Use `/diff` to inspect all changes together. Source tools can list, search, read, create and edit common code formats, tests, build manifests, templates and documentation.

Use `/run go test ./...` or `/run python3 -m unittest` to test a proposal before saving it. The model can ask to run a command and ask separately to see its output. The working directory is a disposable copy of visible sources with pending changes. Commands run with your host permissions and can access the network and files outside the copy. Review scripts and dependencies before approving.

The copy excludes hidden files, symlinks, Git metadata, installed dependency folders, arbitrary JSON, state and variable values in tfvars. It is limited to 4,096 source files, 512 KiB per file and 64 MiB total. Supply language toolchains on PATH. Use the approved working-tree shell for Git and commands that need the original checkout. That shell sees saved files only.

## Work with Terraform

Run these commands from the distribution directory. Replace the root with a trusted Terraform project.

```sh
./terra -C ./examples/hello inspect
./terra -C ./examples/hello check
./terra -C ./examples/hello verify
./terra -C ./examples/hello review all
./terra controls aws_db_instance
./terra docs hashicorp/random random_pet 3.7.2
```

| Command | What it checks |
| --- | --- |
| `inspect` | Native HCL declarations, references, constraints and root provider selections |
| `check` | Syntax, duplicate declarations, module hygiene and common insecure literals |
| `verify` | Recursive formatting and root validation on a temporary copy using the existing provider installation |
| `verify fresh` | Temporary initialization with the backend disabled, followed by verification. Existing lock files are read-only |
| `schema hashicorp/aws aws_s3_bucket` | Installed argument modes, types, sensitive fields and nested block requirements |
| `draft hashicorp/random random_integer port` | Required fields and typed inputs for a new resource from an installed schema |
| `docs hashicorp/aws aws_s3_bucket` | Public HashiCorp provider docs at the locked release. Use `data.TYPE` for data sources |
| `rename TYPE.OLD NEW` | Preview a whole-resource rename with references and migration history |
| `review test` | Terraform tests whose runs explicitly use `command = plan` |
| `review all` | TFLint, Trivy, Checkov, tfsec, Terrascan, KICS, Gitleaks and Conftest with OPA |
| `review checkov` | Select one scanner by its lowercase name |
| `controls TYPE` | Applicable security criteria to consider before coding |
| `plan plan.json` | Replacements, deletions, moves, drift, unknown values and selected exposure changes |
| `policy plan.json` | Local plan evaluation against the embedded AWS, Azure and Google Cloud rules |
| `cloud aws` | Active AWS account and identity. Use `azure` or `gcp` to inspect another CLI |
| `web QUERY` | Brave search results with source links |

`plan` and `policy` read the JSON produced by `terraform show -json`. Pipe the output directly to avoid creating an extra sensitive file.

```sh
terraform show -json my.plan | terra plan
terraform show -json my.plan | terra -json policy
```

Use the included `./libexec/terraform` if Terraform is absent from your PATH. Generate plans separately in an environment authorized for provider reads. Read [policy scope](docs/policies.md) before interpreting the results.

## Script a change

Flags precede subcommands. Prompt mode writes the answer to stdout and progress to stderr. Edit mode reserves stdout for a unified patch. Both modes leave the working tree unchanged. The model has 24 requests per task by default. Change the budget with `-steps`.

```sh
./terra -C examples/hello -p "Explain the contract between the input and the output."
./terra -C examples/hello -allow-verify -edit \
  "Rename terraform_data.service to edge and preserve its state address with a move." > proposed.patch
git -C examples/hello apply --check < proposed.patch
```

Headless requests deny interactive approvals. `-allow-verify` permits running installed Terraform plugins for validation. With `-edit`, it requires successful validation before a patch containing Terraform changes is printed. The switch leaves fresh initialization, cloud access, public lookups, scanners and arbitrary shell commands disabled for the model. Direct CLI commands such as `terra run "go test ./..."` run the requested tool.

`-json` is available for `check`, scanner reports and `policy`. Exit 2 indicates a high or syntax finding in `check`, a scanner finding, or a failed plan control. Exit 1 indicates an execution error. Read individual tool statuses for missing, skipped or incomplete coverage.

## Develop

```sh
go build -o terra ./cmd/terra
go test ./...
go vet ./...
python3 scripts/acceptance.py ./terra
```

A source build uses tools on PATH. The portable build includes Terraform and all eight scanners. See [contributing](CONTRIBUTING.md), [architecture](docs/architecture.md), [security](SECURITY.md), [third-party components](THIRD_PARTY.md), [harness research](docs/harnesses.md) and [Terraform evidence](docs/terraform-evidence.md).

This preview is private. A public release and a project-wide open-source license have not been approved.
