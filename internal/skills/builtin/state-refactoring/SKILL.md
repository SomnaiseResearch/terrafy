---
name: state-refactoring
description: "Rename, move, split or stop managing resources without destroying them, using moved, removed and import blocks instead of manual state commands."
---
# Refactoring without destroying infrastructure

Changing a resource address (rename, move into a module, switch count to for_each) makes Terraform plan a destroy and a create unless you declare the move.

## Renaming
Rename with `tf_rename` (from, to; write=false first): it renames the block and every reference (in the module, in callers' inputs and output reads, in variable files and in `terraform_remote_state` readers), adds the moved block for resources and module calls, keeps older moved blocks as history, and proves with a virtual plan that only moves happen.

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

## Extracting a module
To move resources of a module into a new child module, use `tf_extract_module` (move, to; write=false first): it writes the module with what the resources read passed in as variables and what the rest reads from them as outputs, one moved block per object, and proves with a virtual plan that only moves happen. Do not do this by hand: a missed moved block destroys and recreates the object, and a missed reference breaks the plan.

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

## Splitting a big state
A root module with hundreds of resources plans slowly and makes every change risky. `tf_split` moves resources and module calls (globs allowed) into a new root module: it writes removed blocks with `destroy = false` into the old root, import blocks (by resource identity where the provider records one) into the new one, outputs and `terraform_remote_state` reads for values that cross, and a backend with its own key. Values may cross one way only: if each side would read the other, move more or less. Run it with write=false first: it proves the split in a scratch copy (both modules validate; with a state, both halves plan offline with no change). Good cuts follow how often things change and stateful against stateless: network and data stores apart from the services that change daily. The user applies: the new root first when the old one reads its outputs.

## import (Terraform 1.5+)
Adopt existing infrastructure; see the import-existing skill.

## Verify
- `tf_diff` proves a refactor without credentials or state: it applies the last commit (`base`: another git revision, or `turn` for the files as they were when the turn began, which needs no git) with mocked providers and plans the working tree against it. A refactor shows only moves; anything else is listed with the arguments it changes, and destroyed objects that match new ones come with the moved block to add. A dropped tag or a reference to the wrong object shows here too.
- `tf_plan` against the real state must then show the moves (`moved from`) and no destroy or replace of the moved resources. If it still destroys something, the mapping is wrong: compare addresses with `tf_state` op=list.

## Avoid
`terraform state mv` and `state rm` change state immediately and leave no record in code; Terrafy treats them as dangerous. Use them only when blocks cannot express the change, and only with the user's explicit approval.
