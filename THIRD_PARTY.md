# Components and provenance

This is the internal Apple Silicon preview. The repository records Go dependencies in `go.mod` and `go.sum`, Python dependencies in `packaging/checkov.lock` and binary pins in `packaging/bundle.py`. The assembled directory records versions in `versions.json` and file digests in `manifest.json`. Use `./terra integrity` to check the listed files against the digest embedded in the executable. Verify the archive separately before trusting the executable.

| Component | Preview version | Source |
| --- | --- | --- |
| Terraform | 1.15.6 | [HashiCorp](https://github.com/hashicorp/terraform) |
| Trivy | 0.71.1 | [Aqua Security](https://github.com/aquasecurity/trivy) |
| tfsec | 1.28.14 | [Aqua Security](https://github.com/aquasecurity/tfsec) |
| TFLint | 0.61.0 | [Terraform Linters](https://github.com/terraform-linters/tflint) |
| Terrascan and rules | 1.19.9 | [Tenable](https://github.com/tenable/terrascan) |
| KICS and queries | 1.5.1 | [Checkmarx](https://github.com/Checkmarx/kics) |
| Gitleaks | 8.30.1 | [Gitleaks](https://github.com/gitleaks/gitleaks) |
| Conftest | 0.71.1 | [Open Policy Agent](https://github.com/open-policy-agent/conftest) |
| Checkov | 3.3.0 | [Bridgecrew](https://github.com/bridgecrewio/checkov) |
| CPython for Checkov | 3.12.16 | [Standalone Python builds](https://github.com/astral-sh/python-build-standalone) via uv |
| Embedded OPA | 1.23.2 | [Open Policy Agent](https://github.com/open-policy-agent/opa) |

The bundle carries available binary and Go module notices under `licenses/`. Python distribution metadata sits with the runtime and installed libraries in `support/`. See the separate [AWS research attribution](internal/policy/aws/NOTICE.md) and [policy scope](docs/policies.md). No model weights, provider plugins, cloud CLIs, access keys or user plans are shipped.

The project has no approved public license yet. Before external distribution, review third-party licenses and notices, CIS material, upstream updates, supported architectures, signing and security reporting. Include this inventory when reviewing any changes to the archive.
