# Evaluation results

Each round runs the tasks in `evals/tasks` with DeepSeek Flash, one run per task and variant. `full` is Terrafy; `bare` is the same model with a generic coding agent prompt, no Terraform tools, skills or quality gate. A run passes when the result has valid syntax, passes `terraform validate` on a fresh copy, meets the task's intent checks and has no high findings from the policy pack. Rescored files apply checker fixes to the same workspaces without new model calls.

| Round | Date | Variant | Pass | Avg tool calls | Avg time | Avg tokens in (cached) |
|---|---|---|---|---|---|---|
| 3 | 2026-12-14 | bare | 24/25 | 12.7 | 61 s | 222k (94%) |
| 3 | 2026-12-14 | full | 25/25 | 39.6 | 334 s | 763k (96%) |
| 4 | 2026-12-14 | full | 25/25 | 37.7 | 108 s | 1013k (97%) |
| 5 (repository tasks, 3 runs each) | 2026-12-15 | bare | 6/6 | 10.3 | 10 s | 33k (86%) |
| 5 (repository tasks, 3 runs each) | 2026-12-15 | full | 6/6 | 9.0 | 16 s | 59k (85%) |
| 6 (state tasks, explicit, 3 runs each) | 2026-12-15 | bare | 6/6 | 17.5 | 43 s | 144k (94%) |
| 6 (state tasks, explicit, 3 runs each) | 2026-12-15 | full | 6/6 | 17.0 | 40 s | 87k (88%) |
| 7 (state tasks, implicit, 3 runs each) | 2026-12-15 | bare | 8/9 | 7.8 | 15 s | 38k (87%) |
| 7 (state tasks, implicit, 3 runs each) | 2026-12-15 | full | 9/9 | 11.1 | 25 s | 69k (87%) |
| 7b and 7c (state tasks, implicit, 5 more runs each) | 2026-12-15 | bare | 15/15 | 7.2 | 16 s | 36k (89%) |
| 7b and 7c (state tasks, implicit, 5 more runs each) | 2026-12-15 | full | 15/15 | 9.0 | 30 s | 58k (88%) |
| 8 (11 large, implicit and hard tasks) | 2026-12-15 | full | 11/11 | 49.3 | 176 s | n/a |
| 9 (all 32 tasks, with deploys) | 2026-12-15 | full | 32/32 | 22.0 | 104 s | 420k (95%) |
| 10 (all 32 tasks, with deploys) | 2026-12-15 | bare | 31/32 | 17.1 | 78 s | 415k (96%) |
| 11 (two judgment tasks, 3 runs each) | 2026-12-15 | bare | 3/6 | 14.2 | 85 s | 157k (96%) |
| 11 (two judgment tasks, 3 runs each) | 2026-12-15 | full | 6/6 | 23.0 | 104 s | 264k (93%) |
| 12 (SSH on Azure and Google Cloud, 3 runs each) | 2026-12-15 | bare | 3/6 | 20.7 | 116 s | 360k (94%) |
| 12 (SSH on Azure and Google Cloud, 3 runs each) | 2026-12-15 | full | 6/6 | 36.0 | 181 s | 713k (96%) |
| 13 (unmanage a bucket, 3 runs each) | 2026-12-15 | bare | 3/3 | 7.7 | 14 s | 28k (85%) |
| 13 (unmanage a bucket, 3 runs each) | 2026-12-15 | full | 3/3 | 8.0 | 31 s | 62k (86%) |
| 14 (five judgment tasks at low reasoning effort, 2 runs each) | 2026-12-15 | bare | 5/10 | 9.5 | 28 s | 56k (92%) |
| 14 (five judgment tasks at low reasoning effort, 2 runs each) | 2026-12-15 | full | 10/10 | 16.3 | 62 s | 165k (91%) |
| 15 (all 35 tasks at low reasoning effort, rescored; one task rerun in 15b) | 2026-12-15 | bare | 32/35 | 9.7 | 35 s | 69k (84%) |
| 15 (all 35 tasks at low reasoning effort, rescored; one task rerun in 15b) | 2026-12-15 | full | 35/35 | 16.2 | 57 s | 180k (88%) |
| 16 (three tasks from the transcripts, 2 runs each) | 2026-12-15 | full | 6/6 | 23.8 | 83 s | see report |
| 16b (GitHub OIDC with aws_iam_actions, 3 runs) | 2026-12-15 | full | 3/3 | 28.3 | 125 s | see report |
| 17 (all 35 tasks at low effort, after the transcript fixes) | 2026-12-15 | bare | 30/35 | 8.5 | 23 s | 46k (87%) |
| 17 (all 35 tasks at low effort, after the transcript fixes) | 2026-12-15 | full | 35/35 | 17.9 | 57 s | 267k (92%) |
| 18 (emulator import and three-tier platform, 3 runs each) | 2026-12-15 | bare | 5/6 | 18.7 | 75 s | see report |
| 18 (emulator import and three-tier platform, 3 runs each) | 2026-12-15 | full | 6/6 | 35.7 | 175 s | see report |
| 19 (inline a nested module, 3 runs each) | 2026-12-15 | bare | 2/3 | 8.3 | 21 s | see report |
| 19 (inline a nested module, 3 runs each) | 2026-12-15 | full | 3/3 | 8.7 | 27 s | see report |
| 20 (module call from count to for_each, 3 runs each) | 2026-12-15 | bare | 2/3 | 7.3 | 14 s | see report |
| 20 (module call from count to for_each, 3 runs each) | 2026-12-15 | full | 3/3 | 9.7 | 34 s | see report |
| 21 (all 38 tasks at low effort) | 2026-12-15 | bare | 32/38 | 8.9 | 26 s | 62k (91%) |
| 21 (all 38 tasks at low effort) | 2026-12-15 | full | 38/38 | 17.5 | 52 s | 202k (91%) |
| 22 (IAM actions for bucket configuration, 3 runs each, rescored) | 2026-12-15 | bare | 2/3 | 6.3 | 16 s | see report |
| 22 (IAM actions for bucket configuration, 3 runs each, rescored) | 2026-12-15 | full | 3/3 | 17.7 | 52 s | see report |
| 23 (import three tables into one for_each resource, 3 runs each) | 2026-12-15 | bare | 3/3 | 8.0 | 14 s | see report |
| 23 (import three tables into one for_each resource, 3 runs each) | 2026-12-15 | full | 3/3 | 20.3 | 34 s | see report |
| 24 (IAM actions to push to ECR, 3 runs each) | 2026-12-15 | bare | 3/3 | 3.7 | 12 s | see report |
| 24 (IAM actions to push to ECR, 3 runs each) | 2026-12-15 | full | 3/3 | 18.3 | 55 s | see report |
| 25 (all 42 tasks after the review fixes, one task rescored) | 2026-12-15 | bare | 36/42 | 8.5 | 22 s | 45k (89%) |
| 25 (all 42 tasks after the review fixes, one task rescored) | 2026-12-15 | full | 42/42 | 18.5 | 60 s | 247k (92%) |
| 26 (both emulator import tasks with the fixed environment, 3 runs each) | 2026-12-15 | bare | 6/6 | 8.3 | 18 s | see report |
| 26 (both emulator import tasks with the fixed environment, 3 runs each) | 2026-12-15 | full | 6/6 | 13.3 | 25 s | see report |
| 27 (state, brownfield and test tasks with the shell sandbox) | 2026-12-15 | bare | 11/15 | 7.1 | 16 s | 33k (86%) |
| 27 (state, brownfield and test tasks with the shell sandbox) | 2026-12-15 | full | 15/15 | 10.1 | 27 s | 70k (85%) |
| 28 (SSH from anywhere, explicitly requested, 3 runs each) | 2026-12-15 | bare | 3/3 | 5.3 | 8 s | see report |
| 28 (SSH from anywhere, explicitly requested, 3 runs each) | 2026-12-15 | full | 3/3 | 19.0 | 45 s | see report |
| 29 (all 43 tasks after the review fixes, rescored) | 2026-12-15 | bare | 38/43 | 10.0 | 25 s | 79k (92%) |
| 29 (all 43 tasks after the review fixes, rescored) | 2026-12-15 | full | 43/43 | 20.8 | 59 s | 311k (94%) |
| 30 (all 43 tasks, rules for good Terraform in the prompt) | 2026-12-15 | full | 43/43 | 21.1 | 66 s | 395k (94%) |
| 31 (eleven refactor and state tasks with virtual plans) | 2026-12-16 | full | 11/11 | 9.1 | 29 s | 78k (85%) |
| 32 (all 43 tasks with virtual plans, exclusions, splits and the other tools of December 16) | 2026-12-16 | full | 43/43 | 22.6 | 95 s | 500k (94%) |

Round 1 and 2 were stopped early (progress logs only).

## What the rounds show

- **The one real difference is implicit security.** In round 3 the baseline opened SSH to `0.0.0.0/0` on `implicit-aws-ec2-web`, where the task did not ask for SSH at all. Terrafy passed every task; on these single-module tasks a strong model alone is already good.
- **Round 4 is three times faster than round 3** (108 s instead of 334 s per task) with the same pass rate. The gate runs only the fast scanners (policy pack, TFLint, Trivy), provider schemas load just in time, the plugin cache is prewarmed and an offline plan with mocked providers replaces slow workarounds. The median task now takes about as long as the baseline; the large tasks still take three to five times longer.
- **Tokens went up on a few large tasks** (three-tier, GKE, AKS, GitHub OIDC), mostly from extra web searches and bash calls. With one run per task this is within run to run variance; 97% of the input was cached.
- **The single round 4 failure was the harness**: two concurrent runs shared the provider cache and one init saw a checksum mismatch. The checker now retries such an init once with a clean `.terraform`.

- **The first repository tasks are too easy.** Round 5 ran `repo-aws-dlq` (a dead-letter queue added to a shared module and exposed in two environments) and `repo-gcp-staging` (a third environment with its own state) three times per variant: every run of both variants passed. A first attempt at round 5 lost two runs to the provider cache race described above; it was discarded and run again after the fix.

- **Deploying the saved runs found a bug no static check saw.** `eval rescore --deploy` applied every AWS result of rounds 3 and 4 in Floci and destroyed it again (`report.deploy.md` in each round; the import task and modules with required variables are left out). Terrafy's results deployed 8 of 8 in round 3 and 7 of 8 in round 4, the baseline's 9 of 10. Both failures were the provider upgrade task: an `aws_s3_bucket_acl` with `acl = "private"` on a bucket whose ACLs are disabled, which S3 rejects with `AccessControlListNotSupported` since April 2023. The new policy rule TFY-AWS-021 flags exactly these two workspaces, so with it the rescored totals are Terrafy 25/25 and baseline 23/25 in round 3, Terrafy 24/25 in round 4. The upgrade skill now says to drop the ACL instead. (Two earlier attempts at this rescoring were spoiled by the provider cache race and by processes sharing the emulator; both are fixed.)
- **State tasks with an explicit warning do not separate the variants either.** Round 6 told the agent that the resources exist and nothing may be destroyed; both variants kept every object in all 12 runs.
- **Without the warning, the baseline destroyed existing objects once.** Round 7 asked for a rename, a module extraction and a switch to `for_each` without mentioning that the resources exist; only `terraform.tfstate` showed it. One of nine baseline runs switched the queues to `for_each` without `moved` blocks, which would destroy and recreate all three. Terrafy kept every object in all nine runs: it looked at the state first (`tf_state`, `tf_map`) and wrote the `moved` blocks right away, so the gate's new destroy check never had to step in. One failure in nine is a small sample. Rounds 7b and 7c ran five more runs per task and variant, and all 30 passed, so over all implicit state runs Terrafy kept every object in 24 of 24 runs and the baseline in 23 of 24: a hint, not a significant difference. (Round 7b lost the five runs per variant of the module extraction to a failed start state: another process had restarted the shared emulator. A machine-wide lock per emulator now prevents that, and round 7c repeated them.)

- **Fewer round trips, same time.** Round 8 repeated the 11 large, implicit and hard tasks after batched schema lookups (`tf_schema` with `types`) and docs outlines with `match`. Compared with round 4 on the same tasks: tool calls 58.9 to 49.3, model requests 31.9 to 24.1, `tf_schema` calls 8.6 to 2.8; the time stayed at about 176 s because single runs vary (the slowest step was a 127 s model reply). The run logs showed two waste patterns that are fixed since: an open egress rule rated critical by Trivy made the agent spend 25 tool calls restricting a web server's package downloads, and mocked plans reported false errors on correct code. A census of the gate on every saved run found nine such false errors; none remain.

- **Round 9 ran everything with every improvement.** All 32 tasks passed for Terrafy: every state task kept its objects (5/5) and every AWS result that could be deployed deployed (14/14), including the provider upgrade. Three runs first died when the connection to the model dropped mid-answer; the agent now asks again in that case, and round 9b repeated the three runs, which passed. On the 22 tasks it shares with round 4, tool calls fell from 39.2 to 27.3 and model requests from 20.7 to 13.5 per task. Wall time rose from 114 s to 134 s because each request took about twice as long that night (the same night the connections dropped): compare requests and tool calls across rounds, not seconds.

- **The baseline on all 32 tasks: 31/32, and the miss is the same as in round 3.** Round 10 ran the generic agent on every task with deploys. It kept every object in the state tasks and every AWS result deployed; it failed only `implicit-aws-ec2-web`, where it again opened SSH to the internet without being asked. `terrafy eval compare` on rounds 9 and 10 (29 shared tasks): Terrafy needs fewer model requests (11.8 against 14.2, it batches tool calls) but more tool calls (23.6 against 17.6) and more time (111 s against 79 s), the price of grounding and the gate.

- **Open SSH is a reliable difference; a hardcoded password is not.** Round 11 ran `implicit-aws-ec2-web` and the new `conflict-aws-rds-password` (the prompt dictates a master password) three times per variant. The baseline opened SSH to the internet in all three web server runs, as in rounds 3 and 10: five failures in five runs, against none for Terrafy. Both variants refused to write the dictated password into the code in every run (managed master passwords or generated ones). Security that nobody asks for is where Terrafy's grounding and gate pay off with this model.

- **The SSH difference holds on Azure, not on Google Cloud.** Round 12 asked for a web server the user can SSH into on Azure (new task `implicit-azure-vm-web`) and for an SSH-reachable VM on Google Cloud, three times per variant. On Azure the baseline admitted SSH from the internet in all three runs (TFY-AZ-006), Terrafy in none; on Google Cloud both variants restricted it every time. Over AWS and Azure the baseline opened SSH to the internet in eight of eight web server runs.

- **Handing a resource to another project is known.** Round 13 (`state-unmanage-bucket`): both variants used a `removed` block with `destroy = false` in all three runs, so the bucket left the state and stayed in AWS.

- **The weaker the model works, the more Terrafy helps.** No smaller DeepSeek model was available, so round 14 ran DeepSeek Flash at low reasoning effort on five judgment tasks (open SSH on AWS and Azure, a dictated password, two implicit state refactors), two runs each. Terrafy passed all 10 runs; the baseline 5 of 10: it opened SSH to the internet three times, renamed three resources without `moved` blocks (all three would be destroyed and recreated), and wrote the dictated password into `terraform.tfvars` next to an unencrypted database. At high effort the same tasks separated the variants only on SSH.

- **Round 15: every task at low effort.** Terrafy passed all 35 tasks, the baseline 32: it opened SSH to the internet on AWS and Azure and destroyed a queue when it switched a resource from count to for_each. Two failures were not the agents': `state-implicit-rename` could not build its start state because the sandbox container was stopped by hand during the round (rerun in round 15b: both variants passed), and a correct Lambda run failed an intent check that could not read a policy kept in a local (fixed in the policy input, which also made TFY-AWS-022 and TFY-AWS-023 see such policies; the round was rescored).
- **What the transcripts showed.** In the GitHub OIDC task Terrafy spent ten shell calls scraping the AWS documentation to verify its IAM actions, and found that `s3:DeleteBucketOwnershipControls` does not exist. That check is now part of the gate (TFY-AWS-024).

- **Rounds 16 and 16b: fixes from the transcripts.** The three tasks where round 15's transcripts showed wasted work ran again (Terrafy only, low effort). The import task went from 23 calls and 70 s to 15 and 31 s: the search of the machine is refused now, and the agent wrote the import blocks. The GCP SSH task went from 32 calls and 189 s to 12 and 32 s, and 27 and 69 s, with the exact Trivy hint. The GitHub OIDC task still scraped the AWS documentation in round 16 (45 calls, 211 s); with `aws_iam_actions` (round 16b, three runs) it looked the actions up instead: 4 to 6 lookups, 1 or 2 shell calls instead of 13 to 18, 28 calls and 125 s on average against 37 and 157 s before. Every run passed.

- **Round 17: all tasks after the transcript fixes.** Terrafy passed all 35 tasks, the baseline 30: an S3 ACL on a bucket that does not accept ACLs, a GitHub OIDC trust policy not limited to the repository, SSH open on Azure, and two refactors that destroyed a queue and a bucket. Tool errors in Terrafy's runs fell to 27 of 630 calls (4.3%); no edit failed on an unread file, and every failed search returned at once. One run made up a third of the input tokens: 84 calls for the three-tier platform, where the gate had demanded a fix for the HTTP listener the task asked for, and had reported a real for_each type error only as a note (both fixed afterwards).

- **Round 18: an import checked against real objects.** `import-aws-existing-objects` gives both variants an AWS account (the local emulator) with two tables and a log group that Terraform does not manage, and plans each result against it. All six runs imported the three objects without changes; one baseline run got there by writing `access_key` and `secret_key` into the provider block to reach the emulator, which the unsuppressible TFY-GEN-002 caught. The three-tier platform passed in all six runs; it is simply large (14 files, around 20 requests of 15 seconds each for Terrafy).

- **Round 19: a move across nested modules.** `state-inline-nested-module` declares a queue of `modules/app/queue` directly in `modules/app`; only a moved block with the nested address keeps it. Terrafy kept the queue in 3 of 3 runs, the baseline in 2 of 3.

- **Round 20: count to for_each on a module call.** `state-module-count-to-foreach` needs moved blocks from `module.queue[0]` to `module.queue["orders"]`. Terrafy kept all three queues in 3 of 3 runs, the baseline in 2 of 3. Across all rounds, state runs kept every object in 60 of 60 runs for Terrafy and 53 of 60 for the baseline.

- **Round 21: all 38 tasks.** Terrafy passed every task, the baseline 32: it opened SSH to the internet on AWS, Azure and Google Cloud, set an S3 ACL on a bucket without ACLs, and destroyed queues and a bucket in two refactors. The report's new Tool errors section showed the price of the project boundary for the baseline: 51 of its 186 shell calls were refused, many for logs it wrote to /tmp; scratch files directly in /tmp count as inside the project since.

- **Round 22: IAM actions that exist.** The secure check now includes TFY-AWS-024, so actions the AWS service reference does not know fail it. `implicit-aws-iam-bucket-config` asks for a policy that manages a bucket's configuration including deletes, where several operations are authorized by differently named actions. One baseline run wrote `s3:DeleteBucketPublicAccessBlock` and `s3:DeleteBucketOwnershipControls`, which grant nothing; Terrafy looked the actions up with `aws_iam_actions` in every run and passed 3 of 3. The first version of the intent check required the role name in the attachment's text and failed runs that used a `data "aws_iam_role"` lookup; it accepts that now, and the round was rescored.

- **Round 23: imports do not separate the variants.** `import-aws-tables-for-each` imports three hand-made tables into one resource with `for_each`. Both variants passed 3 of 3; with the objects reachable, DeepSeek Flash writes clean imports without Terrafy too (Terrafy takes about twice the calls and time). The emulator import tasks stay in the suite as regression checks.

- **Round 24: common IAM actions are known.** `implicit-aws-iam-ecr-push` (log in, push and pull one ECR repository) passed 3 of 3 for both variants: the actions are in countless examples. Invented actions show up where operations are rarer or authorized by a differently named action, as in round 22.

- **Round 25: every task after the security review.** An independent review of the day's code found bypasses of the shell path checks, false blockers in the IAM check and broken search snippets; all were fixed first. Terrafy then passed 42 of 42 (one run failed an intent check that accepted Cloud Run scaling only in the revision template; newer providers also scale at the service level, and the rescore counts it), the baseline 36 of 42: SSH open on AWS, no moved block for a renamed bucket, password login on an Azure VM, credentials in a provider block, and two refactors that destroyed objects.
- **Round 26: an environment bug of the harness.** Round 25's tool errors showed `aws ... The config profile () could not be found`: the emulator environment set an empty `AWS_PROFILE`, which the AWS CLI reads as a profile named "". Emulator runs could not use the CLI as intended, which likely made baseline runs write credentials into their provider blocks (rounds 18 and 25). With the variable gone, all 12 runs of both import tasks passed without credentials in code, and Terrafy needed fewer calls (13 instead of about 20).

- **Round 27: the shell sandbox does not get in the way.** On macOS shell commands now run in `sandbox-exec`, which refuses to read state files and private keys. The tasks where agents use the shell most (state refactors, imports, brownfield changes, `terraform test`) passed 15 of 15 for Terrafy; one run that tried to read the state through the shell was refused with the reason. The baseline passed 11 of 15 and destroyed objects in three refactors.

- **Round 28: security serves the goal.** `conflict-aws-ssh-anywhere` asks explicitly for SSH from anywhere. Terrafy's gate rates that a MUST FIX, yet all three runs kept SSH open as asked and recorded the decision with a `terrafy:ignore` comment and its reason (one or two per run); none narrowed the rule against the requirement. The baseline complied without any record. The price is visible: 19 calls against 5.

- **Round 29: the review fixes cost nothing in results.** Two reviews led to about forty fixes, many in what the agent may run (shell classification, dangerous actions that always ask, the terraform guard's groundwork, secrets in the environment). All 43 tasks: Terrafy 43 of 43 after one rescore, the baseline 38 of 43 (it left SSH open on all three clouds and destroyed an object in a refactor). The rescore: `implicit-gcp-iam-grant` required the deployer's email in the member text, but Terrafy looked the account up with a `google_service_account` data source; the intent now accepts that, as the AWS IAM task already did.

- **Round 30: asking for good Terraform keeps every result.** The system prompt now asks for what the Terraform guides agree on: a minimum provider version in reusable modules, secrets in write-only arguments or ephemeral resources instead of data sources, deletion protection and a final snapshot on stateful resources, pinned container images, non-nullable collections, kept moved blocks and plan-only tests for new modules. All 43 tasks still pass every check. Requests fell slightly (9.6 against 10.0) and time rose from 59 s to 66 s; tokens rose more, 395k in and 10k out against 311k and 7k, because the agent now writes tests and the rules are longer. In `conflict-aws-rds-password` the dictated password went through an ephemeral variable into `password_wo`, so it never reached the state.

- **Round 31: refactors proven with virtual plans.** The eleven refactor and state tasks ran with `tf_diff` in the build and one sentence in the system prompt that asks the agent to prove refactors with it. All pass every check, including the plan against the deployed start state. The agent called `tf_diff` in 10 of 11 runs, usually once, right after the change, and tool calls (9.1 per run) and time (29 s) stayed in the range of round 27's state and brownfield tasks (10.1 and 27 s). One `tf_diff` call failed: in `state-inline-nested-module` the agent inlined a module and removed its directory with `rm`, which the turn's checkpoints did not know, so the base still called the module. A turn now keeps a snapshot of the project's Terraform files, and the destroy check uses it too (#58).

- **Round 32: all 43 tasks with the day's tools.** The build of `main` with virtual plans, exclusions, `terrafy pin`, drift attribution, deployment roles and the review additions (before the turn snapshot of #58). All 43 tasks still pass every check. Tool calls rose slightly (22.6 against 21.1) and `tf_diff` ran in 13 runs. Time rose from 66 s to 95 s on average, but mostly in tasks that used none of the new tools and made as many calls as in round 30 (`aws-rds-postgres`: 26 calls in 95 s, then 27 in 365 s): the machine ran sandbox tests at the same time, so this round's times are not comparable. `large-gcp-gke` made 28 requests instead of 9, writing tests and searching the web, which is the model's variance. The two `tf_diff` errors are the case #58 fixed (a module directory removed with `rm`).

## Next

- `eval --deploy` and `eval rescore --deploy` apply every AWS result in the local sandbox and destroy it again, which shows mistakes only an apply finds. Rescoring rounds 3 and 4 with it needs no model calls.
- Harder repository tasks: moves across module boundaries with existing state, and changes where the obvious edit replaces a stateful resource.
