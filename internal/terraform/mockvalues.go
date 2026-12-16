package terraform

import "strings"

// Plausible values for AWS attributes whose format providers check during
// plan, per resource type: a mock provider's random strings fail those
// checks ("invalid ARN", "invalid JSON policy").

const (
	mockAccount = "123456789012"
	mockRegion  = "us-east-1"
	mockPoolID  = "us-east-1_Mock12345"
	mockAPIID   = "abcdef1234"
	mockUUID    = "00000000-0000-0000-0000-000000000000"
)

// awsARNs are ARNs by resource type, with "mock" where the name goes.
var awsARNs = map[string]string{
	"aws_iam_role":                         "arn:aws:iam::" + mockAccount + ":role/mock",
	"aws_iam_policy":                       "arn:aws:iam::" + mockAccount + ":policy/mock",
	"aws_iam_user":                         "arn:aws:iam::" + mockAccount + ":user/mock",
	"aws_iam_group":                        "arn:aws:iam::" + mockAccount + ":group/mock",
	"aws_iam_instance_profile":             "arn:aws:iam::" + mockAccount + ":instance-profile/mock",
	"aws_iam_openid_connect_provider":      "arn:aws:iam::" + mockAccount + ":oidc-provider/token.actions.githubusercontent.com",
	"aws_lambda_function":                  "arn:aws:lambda:" + mockRegion + ":" + mockAccount + ":function:mock",
	"aws_lambda_layer_version":             "arn:aws:lambda:" + mockRegion + ":" + mockAccount + ":layer:mock:1",
	"aws_sqs_queue":                        "arn:aws:sqs:" + mockRegion + ":" + mockAccount + ":mock",
	"aws_sns_topic":                        "arn:aws:sns:" + mockRegion + ":" + mockAccount + ":mock",
	"aws_s3_bucket":                        "arn:aws:s3:::mock",
	"aws_dynamodb_table":                   "arn:aws:dynamodb:" + mockRegion + ":" + mockAccount + ":table/mock",
	"aws_kms_key":                          "arn:aws:kms:" + mockRegion + ":" + mockAccount + ":key/" + mockUUID,
	"aws_kms_alias":                        "arn:aws:kms:" + mockRegion + ":" + mockAccount + ":alias/mock",
	"aws_cloudwatch_log_group":             "arn:aws:logs:" + mockRegion + ":" + mockAccount + ":log-group:mock",
	"aws_cognito_user_pool":                "arn:aws:cognito-idp:" + mockRegion + ":" + mockAccount + ":userpool/" + mockPoolID,
	"aws_secretsmanager_secret":            "arn:aws:secretsmanager:" + mockRegion + ":" + mockAccount + ":secret:mock-AbCdEf",
	"aws_ssm_parameter":                    "arn:aws:ssm:" + mockRegion + ":" + mockAccount + ":parameter/mock",
	"aws_acm_certificate":                  "arn:aws:acm:" + mockRegion + ":" + mockAccount + ":certificate/" + mockUUID,
	"aws_lb":                               "arn:aws:elasticloadbalancing:" + mockRegion + ":" + mockAccount + ":loadbalancer/app/mock/0123456789abcdef",
	"aws_alb":                              "arn:aws:elasticloadbalancing:" + mockRegion + ":" + mockAccount + ":loadbalancer/app/mock/0123456789abcdef",
	"aws_lb_target_group":                  "arn:aws:elasticloadbalancing:" + mockRegion + ":" + mockAccount + ":targetgroup/mock/0123456789abcdef",
	"aws_lb_listener":                      "arn:aws:elasticloadbalancing:" + mockRegion + ":" + mockAccount + ":listener/app/mock/0123456789abcdef/0123456789abcdef",
	"aws_ecs_cluster":                      "arn:aws:ecs:" + mockRegion + ":" + mockAccount + ":cluster/mock",
	"aws_ecs_service":                      "arn:aws:ecs:" + mockRegion + ":" + mockAccount + ":service/mock/mock",
	"aws_ecs_task_definition":              "arn:aws:ecs:" + mockRegion + ":" + mockAccount + ":task-definition/mock:1",
	"aws_ecr_repository":                   "arn:aws:ecr:" + mockRegion + ":" + mockAccount + ":repository/mock",
	"aws_cloudfront_distribution":          "arn:aws:cloudfront::" + mockAccount + ":distribution/E1234567890ABC",
	"aws_wafv2_web_acl":                    "arn:aws:wafv2:" + mockRegion + ":" + mockAccount + ":regional/webacl/mock/" + mockUUID,
	"aws_kinesis_stream":                   "arn:aws:kinesis:" + mockRegion + ":" + mockAccount + ":stream/mock",
	"aws_kinesis_firehose_delivery_stream": "arn:aws:firehose:" + mockRegion + ":" + mockAccount + ":deliverystream/mock",
	"aws_sfn_state_machine":                "arn:aws:states:" + mockRegion + ":" + mockAccount + ":stateMachine:mock",
	"aws_cloudwatch_event_bus":             "arn:aws:events:" + mockRegion + ":" + mockAccount + ":event-bus/mock",
	"aws_cloudwatch_event_rule":            "arn:aws:events:" + mockRegion + ":" + mockAccount + ":rule/mock",
	"aws_db_instance":                      "arn:aws:rds:" + mockRegion + ":" + mockAccount + ":db:mock",
	"aws_rds_cluster":                      "arn:aws:rds:" + mockRegion + ":" + mockAccount + ":cluster:mock",
	"aws_efs_file_system":                  "arn:aws:elasticfilesystem:" + mockRegion + ":" + mockAccount + ":file-system/fs-0123456789abcdef0",
	"aws_route53_zone":                     "arn:aws:route53:::hostedzone/Z0123456789ABCDEFGHIJ",
	"aws_apigatewayv2_api":                 "arn:aws:apigateway:" + mockRegion + "::/apis/" + mockAPIID,
	"aws_api_gateway_rest_api":             "arn:aws:apigateway:" + mockRegion + "::/restapis/" + mockAPIID,
	"aws_vpc":                              "arn:aws:ec2:" + mockRegion + ":" + mockAccount + ":vpc/vpc-0123456789abcdef0",
	"aws_subnet":                           "arn:aws:ec2:" + mockRegion + ":" + mockAccount + ":subnet/subnet-0123456789abcdef0",
	"aws_security_group":                   "arn:aws:ec2:" + mockRegion + ":" + mockAccount + ":security-group/sg-0123456789abcdef0",
	"aws_instance":                         "arn:aws:ec2:" + mockRegion + ":" + mockAccount + ":instance/i-0123456789abcdef0",
}

// arnAttributes are ARN arguments that name another service's object.
var arnAttributes = map[string]string{
	"role_arn":           "aws_iam_role",
	"execution_role_arn": "aws_iam_role",
	"task_role_arn":      "aws_iam_role",
	"policy_arn":         "aws_iam_policy",
	"kms_key_arn":        "aws_kms_key",
	"topic_arn":          "aws_sns_topic",
	"queue_arn":          "aws_sqs_queue",
	"log_group_arn":      "aws_cloudwatch_log_group",
	"target_group_arn":   "aws_lb_target_group",
	"load_balancer_arn":  "aws_lb",
	"listener_arn":       "aws_lb_listener",
	"certificate_arn":    "aws_acm_certificate",
	"secret_arn":         "aws_secretsmanager_secret",
	"function_arn":       "aws_lambda_function",
	"qualified_arn":      "aws_lambda_function",
	"user_pool_arn":      "aws_cognito_user_pool",
	"web_acl_arn":        "aws_wafv2_web_acl",
	"state_machine_arn":  "aws_sfn_state_machine",
	"cluster_arn":        "aws_ecs_cluster",
	"repository_arn":     "aws_ecr_repository",
}

// awsIDPrefixes are the id formats of EC2 objects.
var awsIDPrefixes = map[string]string{
	"aws_vpc": "vpc-", "aws_subnet": "subnet-", "aws_security_group": "sg-", "aws_instance": "i-",
	"aws_internet_gateway": "igw-", "aws_nat_gateway": "nat-", "aws_route_table": "rtb-", "aws_network_interface": "eni-",
	"aws_eip": "eipalloc-", "aws_vpc_endpoint": "vpce-", "aws_launch_template": "lt-", "aws_ami": "ami-", "aws_ebs_volume": "vol-",
	"aws_network_acl": "acl-", "aws_ec2_transit_gateway": "tgw-", "aws_vpc_peering_connection": "pcx-", "aws_key_pair": "key-",
	"aws_customer_gateway": "cgw-", "aws_vpn_gateway": "vgw-", "aws_efs_file_system": "fs-", "aws_ec2_managed_prefix_list": "pl-",
}

// idAttributes are id arguments that name an EC2 object.
var idAttributes = map[string]string{
	"vpc_id": "vpc-", "subnet_id": "subnet-", "security_group_id": "sg-", "instance_id": "i-", "internet_gateway_id": "igw-",
	"nat_gateway_id": "nat-", "route_table_id": "rtb-", "network_interface_id": "eni-", "allocation_id": "eipalloc-",
	"vpc_endpoint_id": "vpce-", "image_id": "ami-", "ami": "ami-", "transit_gateway_id": "tgw-", "prefix_list_id": "pl-",
	"source_security_group_id": "sg-", "default_security_group_id": "sg-", "main_route_table_id": "rtb-", "default_route_table_id": "rtb-",
	"file_system_id": "fs-", "volume_id": "vol-",
}

// awsCheckedValue gives a plausible literal for an AWS attribute whose
// format providers check during plan (ARNs, Cognito pool ids), or "".
// Plans use it; a value they do not check keeps its name-carrying mock.
func awsCheckedValue(typ, a string) string {
	q := func(s string) string { return `"` + s + `"` }
	switch {
	case a == "arn":
		if arn, ok := awsARNs[typ]; ok {
			return q(arn)
		}
		return q("arn:aws:iam::" + mockAccount + ":role/mock")
	case a == "invoke_arn" && typ == "aws_lambda_function":
		return q("arn:aws:apigateway:" + mockRegion + ":lambda:path/2015-03-31/functions/" + awsARNs["aws_lambda_function"] + "/invocations")
	case a == "execution_arn":
		return q("arn:aws:execute-api:" + mockRegion + ":" + mockAccount + ":" + mockAPIID)
	case a == "stream_arn" && typ == "aws_dynamodb_table":
		return q(awsARNs["aws_dynamodb_table"] + "/stream/2026-01-01T00:00:00.000")
	case strings.HasSuffix(a, "_arn"):
		if t, ok := arnAttributes[a]; ok {
			return q(awsARNs[t])
		}
		if arn, ok := awsARNs[typ]; ok {
			return q(arn)
		}
		return q("arn:aws:iam::" + mockAccount + ":role/mock")
	case a == "id" && typ == "aws_cognito_user_pool", a == "user_pool_id":
		return q(mockPoolID)
	}
	return ""
}

// awsLookValue gives a value that looks like the real one where no
// provider checks it: EC2 ids, domain names, URLs and endpoints. Test
// mocks use it, so outputs and assertions read like real values.
func awsLookValue(typ, a string) string {
	q := func(s string) string { return `"` + s + `"` }
	switch {
	case a == "id" && (typ == "aws_kms_key" || typ == "aws_acm_certificate"), a == "key_id" && typ == "aws_kms_key":
		return q(mockUUID)
	case a == "id" && typ == "aws_route53_zone", a == "zone_id" && typ == "aws_route53_zone":
		return q("Z0123456789ABCDEFGHIJ")
	case a == "id" && (typ == "aws_apigatewayv2_api" || typ == "aws_api_gateway_rest_api"), a == "api_id", a == "rest_api_id":
		return q(mockAPIID)
	case a == "id":
		if p, ok := awsIDPrefixes[typ]; ok {
			return q(p + "0123456789abcdef0")
		}
	case idAttributes[a] != "":
		return q(idAttributes[a] + "0123456789abcdef0")
	case (a == "zone_id" || a == "hosted_zone_id") && typ == "aws_cloudfront_distribution":
		return q("Z2FDTNDATAQYW2")
	case (a == "zone_id" || a == "hosted_zone_id") && (typ == "aws_lb" || typ == "aws_alb"):
		return q("Z35SXDOTRQ7X7K")
	case a == "domain_name" && typ == "aws_cloudfront_distribution":
		return q("d111111abcdef8.cloudfront.net")
	case a == "dns_name" && (typ == "aws_lb" || typ == "aws_alb"):
		return q("mock-1234567890." + mockRegion + ".elb.amazonaws.com")
	case a == "bucket_domain_name":
		return q("mock.s3.amazonaws.com")
	case a == "bucket_regional_domain_name":
		return q("mock.s3." + mockRegion + ".amazonaws.com")
	case a == "url" && typ == "aws_sqs_queue", a == "queue_url":
		return q("https://sqs." + mockRegion + ".amazonaws.com/" + mockAccount + "/mock")
	case a == "repository_url":
		return q(mockAccount + ".dkr.ecr." + mockRegion + ".amazonaws.com/mock")
	case a == "api_endpoint":
		return q("https://" + mockAPIID + ".execute-api." + mockRegion + ".amazonaws.com")
	case a == "invoke_url":
		return q("https://" + mockAPIID + ".execute-api." + mockRegion + ".amazonaws.com/prod")
	case a == "endpoint" && typ == "aws_cognito_user_pool":
		return q("cognito-idp." + mockRegion + ".amazonaws.com/" + mockPoolID)
	case a == "address" && (typ == "aws_db_instance" || typ == "aws_rds_cluster"):
		return q("mock.abcdefghijkl." + mockRegion + ".rds.amazonaws.com")
	case a == "endpoint" && (typ == "aws_db_instance" || typ == "aws_rds_cluster"):
		return q("mock.abcdefghijkl." + mockRegion + ".rds.amazonaws.com:5432")
	case a == "secret_string" && typ == "aws_secretsmanager_secret_version":
		return q(`{}`)
	}
	return ""
}
