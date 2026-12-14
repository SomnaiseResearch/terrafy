# Security model

Use Terra in a trusted working directory with a least-privilege identity. For unfamiliar source, run inside a disposable environment without project credentials.

## What leaves the machine

Local inspection, policy evaluation and patch generation do not require a model. A chat request includes the user's message, a partial HCL map, findings, recent conversation and pending changes. The model can ask for visible source files without individual prompts. Choose an endpoint permitted to handle that code. Third-party providers have their own retention policies.

Dedicated file tools reject paths outside the project, symlinks, hidden paths, state, plans, tfvars and unrecognized file extensions. They accept common source and template formats, including YAML. The provider lock file is parsed separately. A dedicated plan evaluator returns control identifiers and verdicts. Raw plan input can contain credentials. Redaction is best effort. Never paste secrets into a prompt, even for a local model.

Public searches and public provider documentation requests reveal the approved search or resource terms. Cloud inspection can share account, identity or project identifiers. Model-requested operations require approval. Direct commands like `terra cloud aws` explicitly request the operation and print the local result. Model and Brave keys are excluded from subprocess environments.

## Execution boundaries

| Capability | Boundary |
| --- | --- |
| Source change | Exact text or structured HCL staged in memory. A human invokes and confirms `/save` |
| Save | Checks disk content before writing, uses per-file temporary files and refuses symlink destinations. A multi-file write can partially succeed after an I/O failure |
| Provider plugins | Schema inspection, validation, initialization and tests can execute code with host permissions |
| Tests | Every run must explicitly select plan. Data sources and providers may still contact services or execute code |
| Scanners | Separate temporary Terraform snapshots. Some tools can consult registries, external modules and machine-local configuration. Run only trusted policies and plugins |
| Shell | Explicit approval for the command, then separate approval for sharing output. Runs on the host as the current user, with access beyond the project and the ability to write files or affect infrastructure |
| Source tests | The agent's `run_tests` uses the same approval steps. It can execute unsaved source, tests and build scripts with host permissions in a temporary directory. Shell commands can inherit cloud credentials. User-entered `terra run` commands print locally |
| Model | No built-in deploy, save or destroy tool. Prompt instructions cannot constrain an approved shell or malicious executable |

Treat generated code as untrusted until reviewed. A temporary copy is a working directory, not an operating-system sandbox. Relative module references and Terraform file functions may access paths beyond it. Use a separate identity or container for untrusted projects. Scanner findings, a successful validation and a proposed plan each describe different things. Review provider versions, state migration, data loss, cost and runtime permissions separately.

Terra keeps conversation state in process memory. System logs, terminal scrollback, shell history, external CLIs and temporary directories can retain data. A crash can leave temporary files behind. Use `/clear` to reset conversation memory and `/discard` for pending changes.

## Reporting

Send a minimal synthetic reproduction privately to Somnaise Research maintainers through an approved channel. Include the Terra and Terraform versions and affected command. Omit live plans, state, API keys, tenant names and raw logs. Establish a public reporting channel before opening the repository.
