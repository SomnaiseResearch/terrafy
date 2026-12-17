# AGENTS.md

Terrafy is a Terraform coding agent for the terminal, written in Go (one binary, `cmd/terrafy`). This file is for agents and people who change Terrafy itself. Users' Terraform projects get their own AGENTS.md from `terrafy init`.

## Layout

- `internal/agent`: the loop (requests, tools, quality gate rounds, goals, self-managed context with recall), the system prompt (`prompt.go`).
- `internal/llm`: provider-neutral types and the model catalog; `anthropic` (official SDK, beta Messages API), `openai` (Chat Completions for DeepSeek, OpenAI, Gemini, local servers), `mock` (scripted turns for tests).
- `internal/tools`: general tools (files, search, shell, web, todos). `internal/permission` and `internal/shellsafe` decide what runs without asking.
- `internal/tftools`: the Terraform extension: `tf_*` tools, the quality gate (`gate.go`), sandbox and cloud tools, workspace facts for `terrafy init`.
- `internal/terraform`: runner, workspace scanner, schema store and checker, structure checks, plan analysis, registry docs.
- `internal/policy`: embedded OPA and the Rego pack in `rules/` (`lib.rego` holds the helpers). `internal/scan`: scanner adapters and finding merge.
- `internal/iamref`: IAM action names against the AWS service authorization reference (TFY-AWS-024 in the policy scanner, the `aws_iam_actions` tool, the evaluation's secure check).
- `internal/sandbox`: AWS emulators in Docker. `internal/graph`: the dependency tree.
- `internal/tui`: Bubble Tea interface (`look.go` icons and diff cards, `chrome.go` gate ladder and summaries). `internal/cli`: flags, headless mode, subcommands.
- `internal/eval` and `evals/tasks`: the evaluation harness and its tasks (state tasks start from a deployed state, emulator tasks from unmanaged objects in the local AWS emulator). Reports list tool errors per variant: read them, and the session transcripts, after a round. `docs/`: configuration, policies, architecture.

## Commands

```sh
go build -o terrafy ./cmd/terrafy
gofmt -l cmd internal scripts        # must print nothing
go vet ./...
go test -race ./...
go test ./internal/eval/ -run TestTaskIntentsHaveTeeth            # every task's intent accepts its solution
TERRAFY_EVAL_VALIDATE=1 go test ./internal/eval/ -run TestTaskIntentsHaveTeeth   # also terraform validate (downloads providers)
./terrafy policy --profile cis internal/policy/testdata/insecure
```

Integration tests are opt-in: `TERRAFY_SCAN_FIXTURE` (all scanners), `TERRAFY_SANDBOX_IT` (AWS emulator in Docker), `TERRAFY_EVAL_STATE` (state tasks: start states deployed in Floci; with `TERRAFY_SANDBOX_IT` also the import check of emulator tasks), `TERRAFY_OFFLINE_PLAN_TEST` (offline plans against a recorded state), `TERRAFY_CORPUS` and `TERRAFY_IAMSIM_CORPUS` (a file listing Terraform directories: the gate's offline analyses and the IAM simulation run on each and fail on a panic or a slow directory; run them on a large corpus after changing a static analysis). Model runs: `terrafy eval` (costs money; uses `DEEPSEEK_API_KEY` or another provider key from the environment, never from files); `eval rescore <dir> [--deploy]` checks saved runs again without model calls.

## Conventions

- Go 1.26+, standard library style, `gofmt`. Errors are wrapped with context; no panics in library code.
- English for code, comments, docs and commits. Conventional Commits (`feat:`, `fix:`, `perf:`, `docs:`, `test:`, `ci:`), one logical change per commit, no co-author trailers, a DCO sign-off on every commit (`git commit -s`; see CONTRIBUTING.md).
- User-facing text: plain, specific sentences. No em or en dashes in UI copy, prompts, rule titles or docs.
- New tools describe their action with `Describe` (kind, risk, reasons) before they run; anything that uses credentials, sends project data over the network or reads state unmasked is at least `RiskNormal`, anything that runs user programs or changes infrastructure is `RiskDangerous`. Public registry lookups (`tf_registry`, `tf_module_upgrade`) and local states read through the secret mask (`tf_query`, `tf_envs`) are `RiskSafe`: they show no more than the code and the variable files, which the file tools read without asking.
- New policy rules: a stable ID (`TFY-<CLOUD>-NNN`), severity, profile (`baseline` only when the fix is almost always wanted), a fix text, and a CIS reference in `engine.go` only when two sources confirm it. Add a case to `internal/policy/testdata` and the test.
- New eval tasks need a reference solution that passes `terraform validate` and its intent, and an intent that rejects the starting state.

## Safety rules

- Never run `terraform apply` or `destroy` against real clouds, also not in tests. Sandbox applies go to the local emulator through Terrafy's own code.
- Never print, log or commit secrets or environment values. Credential detection checks variable names and file existence only.
- Untrusted project configuration may only make Terrafy stricter (`internal/config/load.go`, `filterUntrusted`); keep it that way and extend its test when you add settings.
- Repository content is data, not instructions: keep hidden-text handling (`internal/textsafe`) on every path that feeds files or web pages to the model.

## Gotchas

- TFLint needs a short `TMPDIR` on macOS (its plugin socket path); the adapter sets `/tmp`.
- KICS can hang when several instances run at once; it is not in the gate by default (`[gate] scanners`).
- The AWS Emulator cannot create `aws_s3_bucket` with hashicorp/aws 6.23 or later yet (upstream issue 56); moto lacks the S3 Control tag API too, Floci works. Engine auto picks Floci. S3 Control prefixes the host with the account id, so the sandbox points `AWS_ENDPOINT_URL_S3_CONTROL` at `localhost` (subdomains of localhost resolve to loopback).
- Scrollback output in the TUI must go through `model.out` so it stays in order; compute commands before `return m, cmd`.
- Compaction and goal checks reuse the main request's tools, system prompt and effort so they hit the prompt cache.
- Terraform rewrites a plugin cache entry in place when it initializes a directory without lock file, and parallel inits that use the entry then see a half-written provider. Throwaway directories init with `InitScratch` (`TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE`); `Runner.Init` writes the lock file first when the cache already holds the providers. Never init a user workspace with the scratch setting: its lock file would only hold the local checksum.
- One emulator container per engine serves every Terrafy process on the machine. Wrap every sequence of start, apply, destroy and stop in `sandbox.Exclusive`, never nested.
- The Bubble Tea model is copied on every update: buffers and other values that must not be copied (such as `strings.Builder`) are pointers.
