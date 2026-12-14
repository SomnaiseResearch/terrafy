# Roadmap

What to build next, ranked by evidence from the evaluation (`evals/results`) and the session logs of its runs. Each item names the bottleneck it removes.

## What the evaluation shows so far

Round 3 compared Terrafy with a general coding agent that uses the same model (DeepSeek Flash), tools and harness, but neither the Terraform engine nor the gate, skills or Terraform prompt. After correcting the checker, the results on 25 tasks were:

| | All checks | Avg tool calls | Avg time |
|---|---|---|---|
| Terrafy | 25/25 | 39.6 | 334 s |
| Baseline | 24/25 | 12.7 | 61 s |

- A capable model already writes valid, intent-conforming Terraform for common AWS, Azure and Google Cloud tasks. The baseline failed only where security was not spelled out: it opened SSH to the world.
- Terrafy's cost came from verification overhead, not from the work itself. The overhead had these causes:
  - a hanging KICS scanner;
  - forced plans without credentials;
  - duplicate validate and scan calls;
  - scanners whose ratings contradicted each other;
  - schema calls for every type.
- All of these are fixed (see the git log from `perf(gate)` to `perf(scan)`). Round 4 measures the effect.
- Four checker artefacts had to be fixed on the way. The fix for them is `eval rescore`, which re-checks saved runs without new model calls.

## Next steps, ranked

### 1. Plans without credentials for every cloud
**Bottleneck:**
- Azure and Google Cloud code is checked statically only (schema, validate, policies).
- AWS has the emulator sandbox. No emulators exist for Azure or Google Cloud.

**Build:**
- Generate a throwaway `terraform test` file with `mock_provider` blocks and plan runs, and run it offline.
- Required variables get typed dummy values.
- This catches what `validate` cannot: `for_each` over unknown values, index errors, preconditions, variable validation and `check` blocks.
- Report it as a gate stage ("plan (mocked)").

### 2. Deployability in the gate for AWS
**Bottleneck:** `sandbox_apply` proves that AWS code deploys, but only when the agent decides to call it.

**Build:**
- An optional gate stage `deploy` with target sandbox, running Floci by default (see the sandbox fixes).
- Cache results per configuration hash, so unchanged code is not applied again.

### 3. Cost in the plan review
**Bottleneck:** Plans show what changes, not what it costs.

**Build:** When Infracost is installed (it needs a free API key), add the monthly cost delta to the plan card and the `tf_plan` result. Never estimate costs with the model.

### 4. Terragrunt and HCP Terraform
**Bottleneck:** Many enterprise repositories wrap Terraform in Terragrunt or run it in HCP Terraform, Spacelift or Atlantis.

**Build:**
- Detect `terragrunt.hcl` and run the matching `terragrunt` commands.
- With a `cloud` block, run speculative plans remotely through the HCP API, or through the HashiCorp Terraform MCP server that the README already shows.

### 5. Pull request reviews
**Bottleneck:** Teams review Terraform in pull requests, not in a terminal.

**Build:**
- `terrafy review` posts a comment to the pull request. It contains:
  - the blast radius of the plan;
  - new findings compared with the base branch;
  - structure notes;
  - a short summary.
- Extend the GitHub Action to call it.

### 6. Drift and import at scale
**Bottleneck:** Brownfield work starts from existing cloud resources.

**Build:**
- Combine `cloud_context` inventories with `terraform query` (Terraform 1.14 and later) or aztfexport to generate import blocks for many resources at once.
- Generate a drift report from a refresh-only plan, with each change classified by risk.

### 7. Repository-level evaluation
**Bottleneck:**
- The current tasks are single modules, which a strong model handles well.
- Agents differ most on multi-module repositories with state, environments and moved resources.

**Build:**
- Brownfield tasks on real-sized repositories (three or more modules, two environments).
- Plans with state from the sandbox, so `moved` and import mistakes show up as destroys.
- Several runs per task, so the numbers have spreads.
- A weaker model alongside a strong one: grounding should help weaker models more.

### 8. Model routing
**Bottleneck:** One model does everything, from reading files to final reviews.

**Build:**
- Use `small_model` for exploration and summaries (already wired for explore sub-agents).
- Add a cheap model for the goal check.
- Measure whether quality holds.

## Done recently

- Gate: structure stage, fast scanners, findings blocked only when confirmed, one suppression covering every scanner, TFLint with the cloud rulesets, configuration errors during init blocking.
- Agent: goals, scoped implement sub-agents, recall for self-managed context, credential detection, just-in-time schema grounding.
- `terrafy init` writing AGENTS.md from workspace facts.
- Sandbox: S3 working through S3 Control on localhost, with a Floci fallback.
