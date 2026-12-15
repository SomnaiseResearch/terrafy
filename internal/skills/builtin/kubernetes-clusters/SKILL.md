---
name: kubernetes-clusters
description: "Build managed Kubernetes clusters with Terraform (EKS, AKS, GKE): private API endpoints, secrets encryption, workload identity, node pools, upgrades, and a separate state for what runs inside the cluster."
---
# Kubernetes clusters

## Structure
- Keep the cluster and what runs inside it (namespaces, Helm releases, Kubernetes manifests) in separate root modules with separate states. A kubernetes or helm provider configured from a cluster that the same configuration creates fails on the first plan and after a replacement, because it needs the endpoint before the cluster exists. The second root module reads the cluster with data sources (`aws_eks_cluster`, `azurerm_kubernetes_cluster`, `google_container_cluster`).
- When the team uses the maintained modules, use them pinned to a major version: `terraform-aws-modules/eks/aws`, the Azure Verified Module for AKS, `terraform-google-modules/kubernetes-engine/google`. Check their inputs with tf_docs instead of guessing.

## Secure defaults
Private API endpoint, or a public one limited to known networks:
- EKS: `vpc_config { endpoint_private_access = true, endpoint_public_access = false }`, or `public_access_cidrs` with the office and CI ranges.
- AKS: `private_cluster_enabled = true`, or `api_server_access_profile { authorized_ip_ranges = [...] }`.
- GKE: `private_cluster_config { enable_private_nodes = true }` and `master_authorized_networks_config`.

Secrets encrypted with a customer managed key:
- EKS: `encryption_config { resources = ["secrets"] provider { key_arn = aws_kms_key.eks.arn } }`.
- AKS: `key_management_service { key_vault_key_id = ... }`.
- GKE: `database_encryption { state = "ENCRYPTED" key_name = ... }`.

Workload identity instead of node credentials, so pods get their own narrow permissions:
- EKS: EKS Pod Identity (`aws_eks_pod_identity_association`) or IRSA (an `aws_iam_openid_connect_provider` for the cluster's issuer and roles that trust it).
- AKS: `oidc_issuer_enabled = true`, `workload_identity_enabled = true` and federated identity credentials.
- GKE: `workload_identity_config { workload_pool = "${var.project}.svc.id.goog" }`.

Control plane logs:
- EKS: `enabled_cluster_log_types = ["api", "audit", "authenticator"]`.
- AKS: diagnostic settings to a Log Analytics workspace.
- GKE: Cloud Logging is on by default; keep `logging_config` with at least the system components.

Access:
- EKS: access entries (`access_config { authentication_mode = "API" }`, `aws_eks_access_entry` and `aws_eks_access_policy_association`) instead of editing the aws-auth ConfigMap.
- AKS: Entra ID with Azure RBAC (`azure_active_directory_role_based_access_control { azure_rbac_enabled = true }`) and `local_account_disabled = true`.

Nodes:
- Private subnets, no SSH keys and no public IPs.
- EKS node roles get only AmazonEKSWorkerNodePolicy, AmazonEC2ContainerRegistryReadOnly and the CNI policy (better: the CNI through Pod Identity or IRSA).
- Require IMDSv2 in the launch template (`metadata_options { http_tokens = "required" }`); a hop limit of 1 keeps pods away from the node's credentials.
- GKE: `remove_default_node_pool = true` with `initial_node_count = 1`, and separate `google_container_node_pool` resources.

## Upgrades and replacements
- Pin the Kubernetes version: EKS `version`, AKS `kubernetes_version`, GKE a `release_channel` or `min_master_version`.
- Upgrade the control plane first and node pools after it, one minor version at a time.
- Many node pool arguments force a replacement. Read tf_plan's replacement reasons before applying, and set surge or max unavailable values so workloads move instead of stopping.
- Since google provider 5, `deletion_protection` defaults to true on `google_container_cluster`. A plan that replaces or destroys the cluster fails until it is set to false on purpose; do not flip it to make an error go away.

## Cost
NAT gateways, load balancers created by Services, and node instance types dominate the bill; tf_plan shows the cost change when Infracost is set up.
