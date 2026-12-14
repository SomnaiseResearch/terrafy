# How a request becomes a patch

1. **Understand the root.** The project view reads native HCL files under `-C`. The index lists resources, inputs, outputs, provider selections, aliases and traversal references. It does not evaluate arbitrary expressions. The lock file selects the provider release.
2. **Choose evidence.** The model can inspect release documentation, installed schema and security criteria for a resource. Each tool returns a focused result. Provider schema revisions are distinct from provider release numbers.
3. **Propose.** The agent uses a typed resource builder, exact replacement or a traversal-aware rename. The builder encodes literal values with HCL's writer. Exact edits cover references and nested blocks. Native files are formatted in memory. Syntax errors, duplicate declarations and high-severity rules on a changed file reject the proposal.
4. **Inspect consequences.** Compare resource and module addresses before and after the edit, following whole-address moves within each module. Warn when a former address disappears, a move changes or the addressing mode switches between singleton, count and for_each. This does not resolve instance keys or state.
5. **Verify.** The agent can ask for validation, scanner reports and explicit plan-only tests. A finish attempt with unchecked Terraform edits triggers a verification request. Errors from Terraform reach the next model turn with locations. For general code, `run_tests` puts proposed sources in a temporary working directory. Commands and output sharing need separate approval. Sessions bound model calls, history and tool output.
6. **Decide.** The user reviews the diff and chooses whether to save. Headless edits print a patch. An empty edit gets one retry requiring a tool call. A second empty answer fails, even when the response claims success.

## Package map

| Package | Responsibility |
| --- | --- |
| `cmd/terra`, `internal/ui` | Flag dispatch, terminal history, command completion, approval prompts and colored diffs |
| `internal/agent` | Tool-calling protocol, conversation state, budget and verification checkpoint |
| `internal/project` | Source view, diff construction, conflict detection and persistence |
| `internal/tf` | HCL analysis, provider evidence, typed drafts, refactors, verification and plan review |
| `internal/scan` | Scanner execution, bounded concurrency, OPA policies through Conftest and report projection |
| `internal/policy` | Embedded OPA evaluation on plan JSON and independent Azure and Google Cloud rules |
| `internal/tools`, `internal/runner` | Approval boundary, web search, cloud identity and bounded commands |
| `internal/bundle` | Distribution discovery and manifest verification |

## Limits that matter

Select one native HCL root. Terraform JSON configuration is rejected. Terraform snapshots copy native config, tests and the lock file. They omit tfvars, state, arbitrary template assets, custom scanner files and sibling modules outside the root. Templates or modules outside the snapshot can require separate validation. Existing initialization is used for schema lookup. Fresh verification downloads dependencies in an isolated copy and does not persist its new selections. Reusable modules still need tests in their real consumer roots.

A provider type alone cannot express every argument constraint or remote API behavior. The draft generator emits required inputs and required block counts for supported types. It rejects unsupported nested input representations. Review optional security settings, aliases, names and conflicts before adopting a draft. The model may misunderstand a task or omit evidence. Use the actual verdicts, a plan and functional tests when accepting an edit.
