---
name: state-refactoring
description: "Rename, move, split or stop managing resources without destroying them, using moved, removed and import blocks instead of manual state commands."
---
# Refactoring without destroying infrastructure

Changing a resource address (rename, move into a module, switch count to for_each) makes Terraform plan a destroy and a create unless you declare the move.

## moved (Terraform 1.1+)
```hcl
moved {
  from = aws_s3_bucket.logs
  to   = aws_s3_bucket.access_logs
}

moved {
  from = aws_instance.web
  to   = module.web.aws_instance.this
}

moved {
  from = aws_subnet.private[0]
  to   = aws_subnet.private["eu-central-1a"]
}
```
- One block per moved address; for count to for_each, map every index to its key.
- Keep moved blocks for a while (other workspaces may not have applied yet); removing them later is safe once every state has moved.

## removed (Terraform 1.7+)
Stop managing a resource but keep it in the cloud:
```hcl
removed {
  from = aws_s3_bucket.legacy
  lifecycle {
    destroy = false
  }
}
```

## import (Terraform 1.5+)
Adopt existing infrastructure; see the import-existing skill.

## Verify
- `tf_diff` proves a refactor without credentials or state: it applies the last commit (`base`: another git revision, or `turn` for the files as they were when the turn began, which needs no git) with mocked providers and plans the working tree against it. A refactor shows only moves; anything else is listed with the arguments it changes, and destroyed objects that match new ones come with the moved block to add. A dropped tag or a reference to the wrong object shows here too.
- `tf_plan` against the real state must then show the moves (`moved from`) and no destroy or replace of the moved resources. If it still destroys something, the mapping is wrong: compare addresses with `tf_state` op=list.

## Avoid
`terraform state mv` and `state rm` change state immediately and leave no record in code; Terrafy treats them as dangerous. Use them only when blocks cannot express the change, and only with the user's explicit approval.
