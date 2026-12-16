---
name: drift-remediation
description: "Detect and resolve drift between Terraform code, state and the real cloud: refresh-only plans, deciding with the user whether code or cloud is right, and reconciling with code changes or imports."
---
# Drift

Drift means the real infrastructure no longer matches state and code, usually after manual changes in a console or by another tool.

1. Detect: `tf_plan` with refresh_only=true lists resources changed outside Terraform (drift section) without proposing changes. Each drifted resource carries a risk: a data store deleted outside Terraform is critical (recreating it does not restore data), changed security settings are high, tag-only changes are low. Start with the highest risk.
2. Find out who changed it and how before deciding: `cloud_context` with op=history (cloud, id: the object's ID or name from state, such as sg-0123, a bucket name, an Azure resource ID or a Google Cloud resource name) reads the cloud's audit log (CloudTrail, the Azure Activity Log, Google Cloud's audit logs) and names the last change outside Terraform: principal, operation, time and client (console, CLI, SDK). `terrafy drift` does this for every drifted object. A console change by an on-call engineer during an incident is often meant to stay; one by an unknown principal is a security question first.
3. For each drifted resource decide with the user:
   - The manual change is wanted: update the code to match (the next normal plan must show no changes), or `ignore_changes` for attributes another system owns (for example autoscaling desired counts).
   - The manual change is not wanted: the next normal plan reverts it; explain exactly what will change.
   - The resource was created manually and should be managed: import it (import-existing skill).
4. Never treat "apply the old code" as the fix without explaining what it overwrites. Research on drift reconciliation found that agents wrongly assume applying old configuration fixes drift; reconcile intentionally.
5. Prevent recurrence: restrict console write access, run scheduled refresh-only plans in CI and alert on drift.
