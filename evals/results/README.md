# Evaluation results

Each round runs the tasks in `evals/tasks` with DeepSeek Flash, one run per task and variant. `full` is Terrafy; `bare` is the same model with a generic coding agent prompt, no Terraform tools, skills or quality gate. A run passes when the result has valid syntax, passes `terraform validate` on a fresh copy, meets the task's intent checks and has no high findings from the policy pack. Rescored files apply checker fixes to the same workspaces without new model calls.

| Round | Date | Variant | Pass | Avg tool calls | Avg time | Avg tokens in (cached) |
|---|---|---|---|---|---|---|
| 3 | 2026-12-14 | bare | 24/25 | 12.7 | 61 s | 222k (94%) |
| 3 | 2026-12-14 | full | 25/25 | 39.6 | 334 s | 763k (96%) |
| 4 | 2026-12-14 | full | 25/25 | 37.7 | 108 s | 1013k (97%) |
| 5 (repository tasks, 3 runs each) | 2026-12-15 | bare | 6/6 | 10.3 | 10 s | 33k (86%) |
| 5 (repository tasks, 3 runs each) | 2026-12-15 | full | 6/6 | 9.0 | 16 s | 59k (85%) |

Round 1 and 2 were stopped early (progress logs only).

## What the rounds show

- **The one real difference is implicit security.** In round 3 the baseline opened SSH to `0.0.0.0/0` on `implicit-aws-ec2-web`, where the task did not ask for SSH at all. Terrafy passed every task; on these single-module tasks a strong model alone is already good.
- **Round 4 is three times faster than round 3** (108 s instead of 334 s per task) with the same pass rate. The gate runs only the fast scanners (policy pack, TFLint, Trivy), provider schemas load just in time, the plugin cache is prewarmed and an offline plan with mocked providers replaces slow workarounds. The median task now takes about as long as the baseline; the large tasks still take three to five times longer.
- **Tokens went up on a few large tasks** (three-tier, GKE, AKS, GitHub OIDC), mostly from extra web searches and bash calls. With one run per task this is within run to run variance; 97% of the input was cached.
- **The single round 4 failure was the harness**: two concurrent runs shared the provider cache and one init saw a checksum mismatch. The checker now retries such an init once with a clean `.terraform`.

- **The first repository tasks are too easy.** Round 5 ran `repo-aws-dlq` (a dead-letter queue added to a shared module and exposed in two environments) and `repo-gcp-staging` (a third environment with its own state) three times per variant: every run of both variants passed. A first attempt at round 5 lost two runs to the provider cache race described above; it was discarded and run again after the fix.

## Next

- `eval --deploy` and `eval rescore --deploy` apply every AWS result in the local sandbox and destroy it again, which shows mistakes only an apply finds. Rescoring rounds 3 and 4 with it needs no model calls.
- Harder repository tasks: moves across module boundaries with existing state, and changes where the obvious edit replaces a stateful resource.
