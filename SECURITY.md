# Security policy

Terrafy runs a language model that writes files and runs commands on your machine, next to your cloud credentials.
We treat every report seriously.

## Supported versions

Terrafy is pre-1.0 software. Security fixes go to `main` and to the latest release; older versions receive no
guaranteed backports.

## Report a vulnerability privately

Do not disclose a suspected vulnerability in an issue, discussion, pull request or public fork. Use GitHub's
[private vulnerability reporting](https://github.com/SomnaiseResearch/terrafy/security/advisories/new).

Include, where it is safe:

- the affected command, tool or component, and the version or commit;
- the impact, the preconditions and the smallest reproduction (a minimal Terraform configuration or prompt helps
  most);
- a suggested fix, if you have one;
- your intended disclosure timeline.

Leave out API keys, cloud credentials, Terraform state and details of real accounts. Maintainers aim to acknowledge
reports within five business days, assess severity, coordinate a fix and agree on disclosure. This is a target, not a
service level agreement, and there is no bug bounty.

## What Terrafy protects

Terrafy runs a language model that writes files and runs commands on your machine. These are the boundaries it is built to keep. A way around any of them is a vulnerability:

- **No real infrastructure changes by default.** Applies go to the local AWS emulator, and only configurations whose providers (the whole module tree, as the lock file names them) are AWS or helpers such as random; the credentials of other clouds are removed from the sandbox. Real applies need the `cloud` target and a confirmation for each plan. Outside the `cloud` target, `terraform apply` and `destroy` in a shell command are refused, however the command is quoted or wrapped (`bash -c`, `env`, `sudo`, `xargs`, `find -exec`); with it, they always ask. The quality gate plans with every provider mocked, so it runs no program of a configuration.
- **Protected files.** File tools refuse state files, cloud credentials, private keys and `.env` files. Shell commands that name them ask first. On macOS, shell commands run in a sandbox that cannot read state files or private keys.
- **The project boundary.** Reaching outside the project asks for approval in every permission mode.
- **Untrusted projects.** A project's own configuration can make Terrafy stricter, never looser: it cannot add allow rules, hooks or MCP servers, turn off policies, protected paths or the shell sandbox, or turn on network services, until you trust the project. Its instruction files are read only from inside the project.
- **Approvals.** Dangerous actions ask in every mode, and no allow rule or hook approval lifts that; commands that would show secrets (state, the environment) ask the user even when a hook approves.
- **Repository content is data.** Hidden text in files and web pages is made visible to the model, so it cannot carry instructions unseen.

## What is out of scope

- The static checks of shell commands see what a command line says, not what the programs it starts do. Two runtime guards cover the most important cases: the terraform guard checks every `terraform`, `tofu` and `terragrunt` a script starts by name (not one started by its full path, or after the script changed `PATH`), and on macOS the shell sandbox keeps state files and keys out of reach however a path is built. Anything else a script does runs in `auto` mode without asking. Use `default` mode, Docker or a disposable environment for untrusted code.
- Findings of third-party scanners (Trivy, Checkov, KICS, TFLint) belong to those projects.

## Good-faith research

Use local or explicitly authorised systems, minimise data access, avoid disruption and stop once a vulnerability is
demonstrated. Never test against cloud accounts, registries or services you do not own. Coordinate disclosure
privately so that users can be protected before details are published.
