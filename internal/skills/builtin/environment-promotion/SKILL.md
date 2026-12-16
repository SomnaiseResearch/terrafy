---
name: environment-promotion
description: "Promote a change from one environment to the next (dev, stage, prod) and explain why environments behave differently: compare them with tf_envs, align module and provider versions, plan in the target environment and keep per-environment secrets apart."
---
# Environment promotion

Environments are separate root modules (envs/stage, envs/prod) or workspaces of one root module. Both drift apart over time: a module version raised in stage only, a provider lock that was never updated in prod, an input set by hand.

1. Compare before you change: `tf_envs` without arguments lists the root modules and workspaces. With a and b (or a with workspace_a and workspace_b) it reports what differs: module versions and sources, provider constraints and locked versions, the Terraform version and backend, input values, resources only one side's code declares, deployed objects only one side has, and settings of deployed objects that differ. Read it with the user: some differences are intended (sizes, counts), others are a promotion that never happened.
2. Promote one difference at a time, in this order: provider versions (`tf_upgrade`), module versions (`tf_module_upgrade` names what the new version breaks in the calling code), then code and inputs. The gate's virtual plan shows what each change does to existing objects.
3. Plan in the target environment: `tf_plan` with the target's dir and, for workspaces, `workspace`. A promotion that replaces a database or destroys objects in prod needs the user's explicit decision, even when it was harmless in stage.
4. Secrets: `tf_envs` reports secrets both environments hold with the same value (in variable files or in the states). Give each environment its own secret; never copy prod secrets into a lower environment.
5. Keep environments comparable: the same module sources and code in each, with the differences in variable files (`<env>.tfvars`) rather than in copied code. When the code of two environment directories differs, say so and suggest moving the shared part into a module.
