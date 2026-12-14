---
name: cost-awareness
description: "Keep Terraform changes cost aware: spot expensive resources and settings, right-size, use infracost when installed, and tag for cost allocation."
---
# Cost awareness

Before proposing infrastructure, name the cost drivers so the user can decide:
- NAT gateways (hourly plus per GB), interface VPC endpoints (hourly per AZ), load balancers (hourly), public IPv4 addresses (hourly on AWS).
- Managed databases, caches and search clusters: instance size, Multi-AZ doubles cost, provisioned IOPS.
- Kubernetes control planes (hourly per cluster) and node sizes.
- Data transfer between AZs and regions, and egress to the internet.
- Logging and monitoring ingestion (flow logs, verbose application logs, metrics with high cardinality).
- KMS customer managed keys (monthly per key plus requests).

Practices:
- Non-production: smaller instances, single NAT, no Multi-AZ, scheduled scaling to zero where possible.
- Storage lifecycle rules (transition to cheaper classes, expire old versions).
- Tag every resource with owner and cost center; use provider default tags.
- If `infracost` is installed and configured, `infracost breakdown --path .` estimates monthly cost; it sends resource data to the Infracost pricing API, so ask first.
