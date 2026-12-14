---
name: aws-networking
description: "Design AWS VPCs, subnets, routing, NAT, security groups and VPC endpoints in Terraform with sound defaults and stable addresses."
---
# AWS networking

## VPC layout
- Spread subnets over at least two availability zones (`data "aws_availability_zones"`). Use `for_each` over a map of AZ to CIDR so addresses stay stable when AZs change.
- Compute CIDRs with `cidrsubnet()` from one VPC CIDR; document the plan in variables.
- Public subnets only for load balancers and NAT gateways; workloads in private subnets.
- NAT: one gateway per AZ for production resilience, a single one to save cost in non-production. Decide with the user; NAT gateways are a large fixed cost.
- Gateway endpoints for S3 and DynamoDB are free and keep traffic off NAT; interface endpoints cost per hour and AZ.

## Security groups
- Prefer the separate rule resources `aws_vpc_security_group_ingress_rule` and `aws_vpc_security_group_egress_rule` (one rule per resource, stable addresses) over inline `ingress` and `egress` blocks. Never mix inline rules and separate rule resources for the same group.
- Reference other security groups instead of CIDRs inside the VPC.
- No 0.0.0.0/0 ingress except HTTP or HTTPS on public load balancers. SSH and RDP from the internet are never needed: use SSM Session Manager.
- Set a `description` on groups and rules; changing a group's description forces replacement, so get it right early.

## Flow logs
VPC flow logs to CloudWatch Logs or S3 are cheap insurance for incident response.

Consider the terraform-aws-modules/vpc/aws module (pin the version) instead of writing all of this by hand.
