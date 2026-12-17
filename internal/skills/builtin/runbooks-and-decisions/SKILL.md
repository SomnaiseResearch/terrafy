---
name: runbooks-and-decisions
description: "Write an operations runbook for a root module from its code (what runs, deploying, health, backups and restore, rollback, access, known problems), and record architecture decisions as ADRs that later sessions follow."
---
# Runbooks and decision records

Both are for people who were not in the conversation: an on-call engineer at night, a reviewer next year. Write them from the code and the project's files, never from memory, and say plainly what the code does not have.

## A runbook: docs/runbooks/<root module>.md

1. **What runs.** Get the reference with `tf_module_docs` (write=false): resources, inputs, outputs and the dependency diagram. Describe each component in one or two plain sentences: what it does and what depends on it. Link the module's README for the full reference instead of copying it.
2. **Deploying.** How a change reaches this environment: the pipeline (read the CI configuration, such as `.github/workflows`), who approves, which environments are protected (`[standards] protected`). Plan with `tf_plan` and read the blast radius before anyone applies; never describe applying from a laptop unless the project does that.
3. **Health.** List the alarms, alerts and dashboards the code defines (`aws_cloudwatch_metric_alarm`, `azurerm_monitor_metric_alert`, `google_monitoring_alert_policy` and the like): what each means and the first thing to check when it fires. If there are none, write that there are none.
4. **Data, backups and restore.** For every stateful resource (databases, buckets, tables, volumes, file systems, queues with messages that matter): what protects it in the code (deletion protection, `prevent_destroy`, final snapshots, point-in-time recovery, versioning, backups and retention) and the steps to restore it. Name what is missing as a risk.
5. **Rollback.** Revert the commit and plan again. Before anyone applies a rollback, compare the plans (`tf_plan_compare`) and name what it would replace or destroy. State changes go through `moved`, `import` and `removed` blocks, not by hand.
6. **Access and secrets.** Which roles exist and what they may do (`tf_iam_simulate` without actions summarizes them), where secrets live (Secrets Manager, SSM, Key Vault, Secret Manager; write-only arguments) and how they are rotated.
7. **Known problems.** Notes the quality gate reports for this module (IAM wiring, cost, standards), drift and how to find it (`terrafy drift`), quotas and limits the configuration runs close to.
8. **Contacts and escalation.** Leave a clearly marked placeholder for the team to fill in. Never invent names, channels or phone numbers.

Every step should be something a person can do: the command, the console page, what to look at, what "good" looks like.

## A decision record: docs/adr/NNNN-<slug>.md

Record a decision when the user chooses between real alternatives: a database engine, a network layout, a state backend, single or multiple accounts, a module source, a region. Use the project's existing decision directory and numbering when it has one (docs/adr, docs/decisions and the like); otherwise start docs/adr at 0001.

```markdown
# NNNN. <the decision, as a short title>

Status: accepted (<date>)

## Context
What forced a decision: requirements, constraints, what exists already.

## Options
Each option considered, with its main advantage and drawback.

## Decision
What was chosen, and why it beat the others.

## Consequences
What becomes easier, what becomes harder, what to revisit and when.
```

Terrafy reads the titles of these records at the start of every session ("Recorded decisions" in the system prompt), so later changes follow them. When a change would contradict a recorded decision, say so and ask before going on. To change a decision, write a new record and mark the old one `Status: superseded by NNNN` instead of rewriting it.
