# Roadmap

Terrafy is pre-1.0. This roadmap states direction, not dates. The ranked engineering list, with the evaluation
evidence behind each item, is in [docs/roadmap.md](docs/roadmap.md).

## Now

- Installation without Go: a Homebrew tap, signed checksums and a container image next to the release binaries.
- Brownfield evaluation with real state: provider upgrades with state, renames that force replacement, and a smaller
  model next to a strong one.
- Shorter turns on large tasks: fewer verification round trips without weaker checks.

## Next

- Remote runs: read the speculative plan of HCP Terraform, Spacelift or Atlantis into the same plan analysis, and post
  `terrafy review` next to it.
- Emulator tasks for drift and for imports into modules with `for_each`.
- The shell sandbox on Linux, and the GitHub Action on Windows runners.

## Later

- Deployment checks for Azure and Google Cloud once comparable local emulators exist.
- More policy profiles beyond `baseline` and `cis`, for example for regulated workloads.

Proposals that change a trust boundary, what is sent to model providers or the severity of policy rules go through the
process in [GOVERNANCE.md](GOVERNANCE.md).
