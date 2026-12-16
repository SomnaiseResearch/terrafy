# Roadmap

What to build next, ranked by evidence from the evaluation (`evals/results`) and the session logs of its runs. Each item names the bottleneck it removes.

## What the evaluation shows so far

The full history is in `evals/results/README.md`. In short:

- A capable model already writes valid, intent-conforming Terraform for common AWS, Azure and Google Cloud tasks. The baseline (same model, generic agent) failed where nobody spelled out what a professional does anyway: it opened SSH to the world in eight of eight web server runs on AWS and Azure, destroyed existing queues once in a refactor, and left an S3 ACL that S3 rejects. On all 32 tasks: Terrafy 32/32 (round 9), the baseline 31/32 (round 10).
- Terrafy passed every task except one run with that S3 ACL, which the policy pack now catches. It inspects state before refactors and adds `moved` blocks unprompted.
- Verification overhead was the cost: three times slower than the baseline in round 3. Rounds 4 and 8 cut it (fast scanners, just-in-time schemas, batched lookups, docs outlines): fewer tool calls and requests, but large tasks still take minutes.
- Evaluation runs found more bugs in Terrafy than any review: a TUI crash, a provider cache race, false mocked-plan errors, an over-rated scanner rule that bent the design. Keep running them after every change.

## What practitioners ask for

A survey of the most-reacted open issues of Terraform and OpenTofu and of the tools around them (December 2026) points the same way as the evaluation: the expensive failures are destroys nobody intended, refactors nobody can prove, and plans nobody reads.

- Excluding resources from a plan is the most-reacted open Terraform request ([hashicorp/terraform#2253](https://github.com/hashicorp/terraform/issues/2253), 2105 reactions), globs in `-target` follow ([#2182](https://github.com/hashicorp/terraform/issues/2182), 762).
- `prevent_destroy` stops nothing once its resource block is deleted ([#17599](https://github.com/hashicorp/terraform/issues/17599), 194).
- Big root modules ("Terraliths") are hard to split: [opentofu/opentofu#931](https://github.com/opentofu/opentofu/issues/931) (207) and [#2860](https://github.com/opentofu/opentofu/issues/2860) (115).
- Importing when an object exists and creating it otherwise ([hashicorp/terraform#33633](https://github.com/hashicorp/terraform/issues/33633), 206).
- After the HCP Terraform incident of December 2026, HashiCorp advised pinning dependencies with lock files ([HCSEC-2026-64](https://discuss.hashicorp.com/t/78844)).
- Least-privilege roles for the pipeline that applies a module come from static analysis ([pike](https://github.com/JamesWoolfenden/pike)) or recorded calls ([iamlive](https://github.com/iann0036/iamlive)); neither proves the role is enough.

## Next steps, ranked

### 1. Exclusions and globs for targeted plans
**Bottleneck:** Planning everything except one broken or slow part of a root module needs a hand-written list of `-target` flags, and a target pulls in what it depends on.

**Build:** `terrafy plan --exclude` and glob targets for `terrafy plan` and `tf_plan`: Terrafy expands them against the configuration and the state into `-target` flags, leaves out what depends on an excluded object, and says what that was.

### 2. Virtual plans in reviews
**Bottleneck:** `terrafy review` shows the gate, the destroy risks and the interface checks of a branch, but not what it does to each object unless someone runs a real plan with credentials.

**Build:** The virtual plan of every changed root module in the review comment, grouped by cause, and a warning when a branch changes or removes an output that another root module of the repository reads through `terraform_remote_state`.

### 3. Proposals for state splits
**Bottleneck:** `terrafy split` moves what it is told to and proves it; choosing the cut is still up to the user.

**Build:** Propose cuts from the dependency graph, how often each part changed in git and stateful against stateless, and prove the proposals with virtual plans where no state is available.

### 4. Deployment roles proven in the sandbox
**Bottleneck:** The role a pipeline needs to apply a module is guessed, then widened until the apply works.

**Build:** Record the AWS calls of a sandbox apply and destroy, write the role's policy from them with action names checked against the service reference, and keep it next to the module.

### 5. Pinned dependencies
**Bottleneck:** Module sources follow tags or branches, and lock files often hold one platform only.

**Build:** `terrafy pin` pins git module sources to commits and registry modules to exact versions, and completes lock files for every platform the team uses; the gate notes unpinned sources.

### 6. Drift with its author
**Bottleneck:** `terrafy drift` says what changed outside Terraform, not who changed it or how.

**Build:** Look up each drifted object in CloudTrail, the Azure Activity Log or the Google Cloud audit logs (read-only), name who changed it, when and through what (console, CLI, API), and open a pull request that adopts the change when that is the right fix.

### 7. Brownfield evaluation with real state
**Bottleneck:** Most tasks pass for both variants; the differences show where nobody spells out what a professional does.

**Build:**
- More state tasks: provider upgrades with state and renames that force replacement (moves across nested modules and module calls from count to for_each are in since rounds 19 and 20).
- A weaker model next to a strong one: at low reasoning effort the gap grew from SSH alone to 10/10 against 5/10 (round 14); a smaller model would show more. A local model through Ollama works with Terrafy, but none is installed on the evaluation machine yet.

### 8. HCP Terraform runs
**Bottleneck:** Teams that plan in HCP Terraform, Spacelift or Atlantis see Terrafy's checks only locally.

**Build:** Read the speculative plan of a remote run (HCP API or the HashiCorp Terraform MCP server) into the same plan analysis, and post `terrafy review` next to the runner's plan.

### 9. More emulator tasks
**Bottleneck:** One import task runs against real objects; drift and partial imports do not yet.

**Build:** Emulator tasks for drift (an object changed by hand after the setup, to adopt or revert) and for imports into existing modules with `for_each`, checked the same way: the plan against the emulator shows exactly the expected changes.

### 10. Releases
**Bottleneck:** Releases ship binaries, the GitHub Action and an install script that checks the checksums, but no package manager installs Terrafy yet and the checksums are not signed.

**Build:** A Homebrew tap, signed checksums and a container image published with each release.

## Done recently

- State splits: `terrafy split` and `tf_split` move part of a root module into a new one with removed and import blocks (by resource identity) and prove that neither half changes.
- Virtual plans: `terrafy diff` and `tf_diff` show what a change does to every object without credentials, state or cloud, for every provider, and prove refactors that only move objects.
- From research into what good Terraform needs (the HashiCorp, Google Cloud and AWS guides, the Azure Verified Modules spec, provider issues and incident reports): a second plan after every sandbox apply finds perpetual diffs; the gate notes secrets the state would hold where the provider offers write-only arguments or ephemeral resources; `tf_test_mutate` and `/test` prove with mutants that tests catch mistakes; `terrafy rehearse` applies a change on top of the deployed base version; `terrafy review` checks a module's interface against its callers and reviews changed tfvars, lock files and tests; a state check catches an older or foreign `terraform.tfstate` before a plan; data-loss and image pinning rules (TFY-AWS-026 to 028); workflow checks for the CI the agent writes (TFY-CI-001 to 007); and a system prompt that asks for all of it from the start.
- Images: `@diagram.png` in prompts and the read tool show images to the model, so a diagram becomes Terraform.
- `terrafy upgrade` shows what a provider upgrade breaks before anything changes; background shells for long commands; an install script.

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
