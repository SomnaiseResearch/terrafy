---
name: serverless
description: "Build serverless workloads with Terraform: AWS Lambda with HTTP APIs, Cloud Run, and Azure Functions, with packaging that redeploys on change, scoped invoke permissions, logs with retention, and secrets kept out of environment variables."
---
# Serverless

Check argument names with `tf_schema` for the provider version in use.

## AWS Lambda
- **Packaging:** build the zip with `data "archive_file"` and set `source_code_hash = data.archive_file.x.output_base64sha256`, so a code change redeploys the function. `architectures = ["arm64"]` costs less when the code and its dependencies support it.
- **Logs:**
  - Create the log group yourself: `aws_cloudwatch_log_group` named `/aws/lambda/<function name>` with `retention_in_days`. Point the function at it with `logging_config { log_group = ... }`, or create it before the function. Otherwise Lambda creates one that keeps logs forever.
- **Execution role:** trust `lambda.amazonaws.com` and allow `logs:CreateLogStream` and `logs:PutLogEvents` on that log group (AWSLambdaBasicExecutionRole is broader).
  - Functions in a VPC also need the ENI permissions of AWSLambdaVPCAccessExecutionRole.
  - Look up every other action with `aws_iam_actions`.
- **Who may invoke:** `aws_lambda_permission` with `source_arn` scoped to the caller, for example the API's `execution_arn` with the stage and route, never without `source_arn` for a service principal.
- **Failures:** for asynchronous invocations, configure an on-failure destination (`aws_lambda_function_event_invoke_config`) or a dead-letter queue. `reserved_concurrent_executions` protects downstream systems from bursts.
- **Secrets:** read them at runtime from Secrets Manager or Parameter Store; do not put them into `environment` variables, which end up in the state and the console.

## API Gateway HTTP API
- `aws_apigatewayv2_api` (protocol HTTP) with an `aws_apigatewayv2_integration` of type `AWS_PROXY` and `payload_format_version = "2.0"` for Lambda.
- One `aws_apigatewayv2_route` per `route_key` ("GET /hello").
- An `aws_apigatewayv2_stage` named `$default` with `auto_deploy = true`.
- Access logs (`access_log_settings`) to a log group with retention, and throttling in `default_route_settings`.

## Cloud Run
- `google_cloud_run_v2_service` with a dedicated service account (`template { service_account = ... }`) that has only the roles the code needs, and `scaling` limits.
- `ingress` decides who can reach the URL at the network level; `roles/run.invoker` decides who may call it. Grant `allUsers` the invoker role only for a public endpoint the user asked for.
- Secrets come from Secret Manager (`env { value_source { secret_key_ref { ... } } }`), not from literal environment values.
- Check whether the service has a `deletion_protection` argument in this provider version before plans that replace it.

## Azure Functions
- `azurerm_linux_function_app` (or `azurerm_windows_function_app`) on an `azurerm_service_plan`.
- Configure it with:
  - a managed identity;
  - `https_only = true`;
  - storage access through the identity (`storage_uses_managed_identity = true`) instead of an account key.
- Secrets in app settings are Key Vault references (`@Microsoft.KeyVault(SecretUri=...)`), with the identity allowed to read them.
