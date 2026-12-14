# Roadmap

What to build next, ranked by evidence from the evaluation (`evals/results`) and the session logs of its runs. Each item names the bottleneck it removes.

## What the evaluation shows so far

| Round | Variant | All checks | Avg tool calls | Avg time |
|---|---|---|---|---|
| 3 | Baseline (same model, generic agent) | 24/25 | 12.7 | 61 s |
| 3 | Terrafy | 25/25 | 39.6 | 334 s |
| 4 | Terrafy after the performance work | 25/25 | 37.7 | 108 s |
| 5 | Baseline, repository tasks, 3 runs each | 6/6 | 10.3 | 10 s |
| 5 | Terrafy, repository tasks, 3 runs each | 6/6 | 9.0 | 16 s |

- A capable model already writes valid, intent-conforming Terraform for common AWS, Azure and Google Cloud tasks. The baseline failed only where security was not spelled out: it opened SSH to the world.
- Verification overhead made Terrafy slow in round 3 (a hanging KICS, forced plans without credentials, duplicate validate and scan calls, contradicting scanner ratings, schema calls for every type). Round 4 removed it: three times faster at the same pass rate.
- Single-module tasks and the first repository tasks no longer separate the variants. The evaluation needs checks that see what a reviewer sees: deployments and plans against real state.

## Next steps, ranked

### 1. Brownfield evaluation with real state
**Bottleneck:** The tasks that pass everywhere do not test what loses data in real projects: refactors that destroy or replace existing objects.

**Build (started):**
- State tasks deploy their start files in the sandbox once and give every run the resulting state; each result is planned against it, and every destroyed, replaced or dropped object fails the run (`state-aws-split-modules`, `state-aws-count-to-foreach`).
- More of them: provider upgrades with state, moves across nested modules, `removed` blocks, renames that force replacement.
- Several runs per task, and a weaker model next to a strong one: grounding should help weaker models more.

### 2. Cost in the plan review
**Bottleneck:** Plans show what changes, not what it costs.

**Build:** When Infracost is installed (it needs a free API key), add the monthly cost delta to the plan card, the `tf_plan` result and `terrafy review`. Never estimate costs with the model.

### 3. Terragrunt and HCP Terraform
**Bottleneck:** Many enterprise repositories wrap Terraform in Terragrunt or run it in HCP Terraform, Spacelift or Atlantis.

**Build:**
- Detect `terragrunt.hcl` and run the matching `terragrunt` commands.
- With a `cloud` block, run speculative plans remotely through the HCP API, or through the HashiCorp Terraform MCP server that the README already shows.

### 4. Drift and import at scale
**Bottleneck:** Brownfield work starts from existing cloud resources.

**Build:**
- Combine `cloud_context` inventories with `terraform query` (Terraform 1.14 and later) or aztfexport to generate import blocks for many resources at once.
- Generate a drift report from a refresh-only plan, with each change classified by risk.

### 5. Model routing
**Bottleneck:** One model does everything, from reading files to final reviews.

**Build:**
- Use `small_model` for exploration and summaries (already wired for explore sub-agents).
- Add a cheap model for the goal check.
- Measure whether quality holds.

## Done recently

- Gate: offline plan with mocked providers for every cloud; optional deploy stage in the AWS sandbox with content caching; blocking only on each tool's own rating; structure stage; fast scanners; one suppression covering every scanner; TFLint with the cloud rulesets; configuration errors during init blocking.
- `terrafy review` for pull requests (the gate on the changed modules, Markdown summary, `--post`, `--ai` reviewer notes) and the `review` input of the GitHub Action.
- Evaluation: repository tasks across modules and environments, `--deploy`, state tasks, a retry for provider cache races, and inits in throwaway directories that no longer rewrite the shared provider cache.
- Agent: goals, scoped implement sub-agents, recall for self-managed context, credential detection, just-in-time schema grounding.
- `terrafy init` writing AGENTS.md from workspace facts.
- Sandbox: S3 working through S3 Control on localhost, with a Floci fallback.
