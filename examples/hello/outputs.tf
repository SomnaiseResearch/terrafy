output "service_name" {
  description = "Stable service identifier for downstream modules."
  value       = terraform_data.service.input
}
