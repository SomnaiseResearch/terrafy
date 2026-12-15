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
**Bottleneck:** The tasks that pass everywhere do not test what loses data in real projects: refactors that destroy or replace existing objects.

**Build (started):**
- State tasks deploy their start files in the sandbox once and give every run the resulting state; each result is planned against it, and every destroyed, replaced or dropped object fails the run (`state-aws-split-modules`, `state-aws-count-to-foreach`).
- More of them: provider upgrades with state, moves across nested modules, `removed` blocks, renames that force replacement.
- Several runs per task, and a weaker model next to a strong one: grounding should help weaker models more.

### 2. HCP Terraform and other runners
**Bottleneck:** Teams that plan in HCP Terraform, Spacelift or Atlantis see Terrafy's checks only locally.

**Build:** With a `cloud` block, read the speculative plan of the run (HCP API or the HashiCorp Terraform MCP server) into the same plan analysis, and post `terrafy review` next to the runner's plan.

### 3. Drift and import at scale
**Bottleneck:** Brownfield work starts from existing cloud resources.

**Build:**
- Combine `cloud_context` inventories with `terraform query` (Terraform 1.14 and later) or aztfexport to generate import blocks for many resources at once.
- Generate a drift report from a refresh-only plan, with each change classified by risk.

### 4. Model routing
**Bottleneck:** One model does everything, from reading files to final reviews.

**Build:**
- Use `small_model` for exploration and summaries (already wired for explore sub-agents).
- Add a cheap model for the goal check.
- Measure whether quality holds.

## Done recently

- Gate: a destroy check against the local state, the last commit or the turn's start, exact with an offline plan when a local state exists, including the moved blocks to add; scanner calibration (open egress is not critical); mocked plans with plausible values for CIDRs, ARNs, policies, zones, keys and network ids.
- `tf_plan` and `terrafy plan` plan offline against a local state without credentials; plan analysis pairs deletes and creates into exact moved block hints.
- `tf_schema` looks up several types in one call; `tf_docs` outlines long pages and returns the passages that match.
- Cost: plans show the monthly cost change from Infracost when it is installed and configured (`[cost] infracost`).
- Terragrunt: units are planned and validated with terragrunt (run_cmd and hooks need approval), the gate checks changed terragrunt.hcl files, and the workspace map lists the units. Modules that run in HCP Terraform are marked in the workspace map.
- Model routing for goals: `goal_model` lets a second model judge goals from a transcript.

- Gate: offline plan with mocked providers for every cloud; optional deploy stage in the AWS sandbox with content caching; blocking only on each tool's own rating; structure stage; fast scanners; one suppression covering every scanner; TFLint with the cloud rulesets; configuration errors during init blocking.
- `terrafy review` for pull requests (the gate on the changed modules, Markdown summary, `--post`, `--ai` reviewer notes) and the `review` input of the GitHub Action.
- Evaluation: repository tasks across modules and environments, `--deploy`, state tasks, a retry for provider cache races, and inits in throwaway directories that no longer rewrite the shared provider cache.
- Agent: goals, scoped implement sub-agents, recall for self-managed context, credential detection, just-in-time schema grounding.
- `terrafy init` writing AGENTS.md from workspace facts.
- Sandbox: S3 working through S3 Control on localhost, with a Floci fallback.
