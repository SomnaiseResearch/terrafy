# Roadmap

Terrafy is pre-1.0. This roadmap states direction, not dates. The ranked engineering list, with the evaluation
evidence behind each item, is in [docs/roadmap.md](docs/roadmap.md).

## Now

- Plans people can trust without credentials: exclusions and globs for targeted plans, virtual plans in pull request
  reviews, and warnings when a change breaks another root module's `terraform_remote_state`.
- Splitting big states into smaller root modules, proven to change nothing.
- Supply chain: module sources pinned to commits and lock files for every platform.

## Next

- Deployment roles proven in the sandbox, drift with its author, and pull requests that adopt drift.
- Installation without Go: a Homebrew tap, signed checksums and a container image next to the release binaries.
- Remote runs: read the speculative plan of HCP Terraform, Spacelift or Atlantis into the same plan analysis, and post
  `terrafy review` next to it.
- Brownfield evaluation with real state, emulator tasks for drift and for imports into modules with `for_each`.
- The shell sandbox on Linux, and the GitHub Action on Windows runners.

## Later

- Deployment checks for Azure and Google Cloud once comparable local emulators exist.
- More policy profiles beyond `baseline` and `cis`, for example for regulated workloads.

Proposals that change a trust boundary, what is sent to model providers or the severity of policy rules go through the
process in [GOVERNANCE.md](GOVERNANCE.md).
