# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub: open the repository's **Security** tab and choose **Report a vulnerability**. Do not open a public issue for a security problem. Include what you ran, what happened, and what you expected; a minimal Terraform configuration or command that reproduces it helps most.

## What Terrafy protects

Terrafy runs a language model that writes files and runs commands on your machine. These are the boundaries it is built to keep. A way around any of them is a vulnerability:

- **No real infrastructure changes by default.** Applies go to the local AWS emulator. Real applies need the `cloud` target and a confirmation for each plan. Outside the `cloud` target, `terraform apply` and `destroy` through the shell are refused; with it, they always ask.
- **Protected files.** File tools refuse state files, cloud credentials, private keys and `.env` files. Shell commands that name them ask first. On macOS, shell commands run in a sandbox that cannot read state files or private keys.
- **The project boundary.** Reaching outside the project asks for approval in every permission mode.
- **Untrusted projects.** A project's own configuration can make Terrafy stricter, never looser: it cannot add allow rules, turn off policies, protected paths or the shell sandbox, or turn on network services, until you trust the project.
- **Repository content is data.** Hidden text in files and web pages is made visible to the model, so it cannot carry instructions unseen.

## What is out of scope

- The static checks of shell commands catch the usual ways of reaching a file, not every way: a script can build a path at run time. Outside macOS there is no sandbox behind them. Use Docker or a disposable environment for untrusted code.
- Findings of third-party scanners (Trivy, Checkov, KICS, TFLint) belong to those projects.
