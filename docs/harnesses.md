# Designing a Terraform coding agent

Research notes, 14 December 2026. These are design recommendations. The README describes the shipped interface.

## What to borrow

| Reference | What stands out | Implication for Terraform |
| --- | --- | --- |
| [DeepSeek Harness architecture](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/architecture.md) | Plugins supply the model adapter, tool registry, session log and agent loop. | Use narrow interfaces so a scripted model can exercise the same tool calls as a live model. Keep provider lookups independent of the UI. |
| [Microsoft Freehand](https://github.com/microsoft/FreeHand) | A short prompt, a single shell tool, model-managed context and visible usage. In headless mode, activity goes to stderr and the answer to stdout. | Keep the initial context small. Retrieve one resource at a time. Preserve clean, scriptable output. Require approval for arbitrary commands, especially on machines with cloud credentials. |
| [Claude Code loop](https://code.claude.com/docs/en/how-claude-code-works) and [permission modes](https://code.claude.com/docs/en/permission-modes) | File, web and command results inform the next action. Permission modes govern what the agent may execute. | Offer read-only exploration. Show the proposed change before writing. Feed real diagnostics back into the next turn and disclose skipped checks. |
| [HashiCorp Terraform MCP Server](https://github.com/hashicorp/terraform-mcp-server#tool-filtering) | Registry documentation lookup and HCP Terraform operations live in separate tool sets. | Make public documentation available independently of cloud account access. Return the source URL and version with each result. |

## A concrete failure to design around

Suppose a module uses a locked provider and a search result suggests an argument introduced in a later release. The example looks plausible and passes formatting. How does the agent catch it?

1. Read the selected provider version from the root module’s [dependency lock file](https://developer.hashicorp.com/terraform/language/files/dependency-lock). A version constraint alone can match multiple releases.
2. In an initialized, trusted workspace, inspect the specific resource in [`terraform providers schema -json`](https://developer.hashicorp.com/terraform/cli/commands/providers/schema). Check nested blocks and distinguish writable arguments from computed-only attributes. The resource’s `version` field identifies its schema revision. Use the lock file for the provider release number.
3. Use docs for that release to check behavior and examples. If the matching docs or schema are unavailable, report the gap. A search result for a different version is a lead.
4. Run [`fmt -check`](https://developer.hashicorp.com/terraform/cli/commands/fmt) and [`validate -json`](https://developer.hashicorp.com/terraform/cli/commands/validate) in the affected module. Repair the offending argument and rerun. Validation checks internal consistency. Cloud API behavior and the impact on existing infrastructure remain open.

## How to measure the benefit

Compare runs with and without schema and documentation access using the same model, task, starting files and turn limit. Include an invented argument, a computed-only field, a missing provider and a resource rename. Score the final files with a fixed Terraform version, check address preservation or explicit moves, and count calls and tokens. A refusal to run a command must leave the working tree unchanged. Use synthetic secrets to check that [sensitive state and plan data](https://developer.hashicorp.com/terraform/language/manage-sensitive-data) stay out of transcripts. General coding benchmarks alone cannot establish Terraform accuracy.
