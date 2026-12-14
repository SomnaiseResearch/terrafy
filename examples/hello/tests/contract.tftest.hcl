run "default_name" {
  command = plan
  assert {
    condition     = output.service_name == "api-dev"
    error_message = "The default name should be api-dev."
  }
}

run "reject_unknown_environment" {
  command = plan
  variables {
    environment = "unknown"
  }
  expect_failures = [var.environment]
}
