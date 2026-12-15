# Roadmap

What to build next, ranked by evidence from the evaluation (`evals/results`) and the session logs of its runs. Each item names the bottleneck it removes.

## What the evaluation shows so far

The full history is in `evals/results/README.md`. In short:

- A capable model already writes valid, intent-conforming Terraform for common AWS, Azure and Google Cloud tasks. The baseline (same model, generic agent) failed where nobody spelled out what a professional does anyway: it opened SSH to the world in eight of eight web server runs on AWS and Azure, destroyed existing queues once in a refactor, and left an S3 ACL that S3 rejects. On all 32 tasks: Terrafy 32/32 (round 9), the baseline 31/32 (round 10).
- Terrafy passed every task except one run with that S3 ACL, which the policy pack now catches. It inspects state before refactors and adds `moved` blocks unprompted.
- Verification overhead was the cost: three times slower than the baseline in round 3. Rounds 4 and 8 cut it (fast scanners, just-in-time schemas, batched lookups, docs outlines): fewer tool calls and requests, but large tasks still take minutes.
- Evaluation runs found more bugs in Terrafy than any review: a TUI crash, a provider cache race, false mocked-plan errors, an over-rated scanner rule that bent the design. Keep running them after every change.

## Next steps, ranked

### 1. Brownfield evaluation with real state
**Bottleneck:** Most tasks pass for both variants; the differences show where nobody spells out what a professional does.

**Build:**
- More state tasks: provider upgrades with state and renames that force replacement (moves across nested modules and module calls from count to for_each are in since rounds 19 and 20).
- A weaker model next to a strong one: at low reasoning effort the gap grew from SSH alone to 10/10 against 5/10 (round 14); a smaller model would show more. A local model through Ollama works with Terrafy, but none is installed on the evaluation machine yet.

### 2. HCP Terraform runs
**Bottleneck:** Teams that plan in HCP Terraform, Spacelift or Atlantis see Terrafy's checks only locally.

**Build:** Read the speculative plan of a remote run (HCP API or the HashiCorp Terraform MCP server) into the same plan analysis, and post `terrafy review` next to the runner's plan.

### 3. More emulator tasks
**Bottleneck:** One import task runs against real objects; drift and partial imports do not yet.

**Build:** Emulator tasks for drift (an object changed by hand after the setup, to adopt or revert) and for imports into existing modules with `for_each`, checked the same way: the plan against the emulator shows exactly the expected changes.

### 4. Releases
**Bottleneck:** Releases ship binaries, the GitHub Action and an install script that checks the checksums, but no package manager installs Terrafy yet and the checksums are not signed.

**Build:** A Homebrew tap, signed checksums and a container image published with each release.

## Done recently

- Gate: a destroy check against the local state, the last commit or the turn's start, exact with an offline plan when a local state exists, including the moved blocks to add; scanner calibration (open egress is not critical); mocked plans with plausible values for CIDRs, ARNs, policies, zones, keys and network ids.
- `tf_plan` and `terrafy plan` plan offline against a local state without credentials; plan analysis pairs deletes and creates into exact moved block hints.
- `tf_schema` looks up several types in one call; `tf_docs` outlines long pages and returns the passages that match.
- Cost: plans show the monthly cost change from Infracost when it is installed and configured (`[cost] infracost`).
- Terragrunt: units are planned and validated with terragrunt (run_cmd and hooks need approval), the gate checks changed terragrunt.hcl files, and the workspace map lists the units. Modules that run in HCP Terraform are marked in the workspace map.
- Model routing for goals: `goal_model` lets a second model judge goals from a transcript.
- Drift: rated by what the next apply would undo, checked end to end in the sandbox (a queue changed outside Terraform).
- Emulator tasks in the evaluation: objects that exist but are not managed by Terraform, and a check that plans each result against them (round 18: every run of both variants imported cleanly; one baseline run wrote credentials into its provider block).
- Transcript-driven fixes: IAM actions checked against the AWS service reference (TFY-AWS-024, `aws_iam_actions`), protected files refused in shell commands, reaching outside the project asks in every mode, files printed in full count as read, DuckDuckGo refusals reported, `tf_docs` finds prefixed and data source pages, real for_each type errors block.
- Import at scale for all three clouds: `import_discover` and `terrafy import discover` list existing objects (AWS by type, an Azure resource group, a Google Cloud project through Cloud Asset Inventory) and write import blocks; checked end to end in the sandbox for AWS, where Terraform then generated the configuration.

- Gate: offline plan with mocked providers for every cloud; optional deploy stage in the AWS sandbox with content caching; blocking only on each tool's own rating; structure stage; fast scanners; one suppression covering every scanner; TFLint with the cloud rulesets; configuration errors during init blocking.
- `terrafy review` for pull requests (the gate on the changed modules, Markdown summary, `--post`, `--ai` reviewer notes) and the `review` input of the GitHub Action.
- Evaluation: repository tasks across modules and environments, `--deploy`, state tasks, a retry for provider cache races, and inits in throwaway directories that no longer rewrite the shared provider cache.
- Agent: goals, scoped implement sub-agents, recall for self-managed context, credential detection, just-in-time schema grounding.
- `terrafy init` writing AGENTS.md from workspace facts.
- Sandbox: S3 working through S3 Control on localhost, with a Floci fallback.
