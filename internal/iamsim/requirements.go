package iamsim

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Requirement is something a workload needs from IAM that the
// configuration does not give it.
type Requirement struct {
	// Address is the workload: a function, a mapping, a task definition.
	Address string
	// Role is the role it concerns.
	Role string
	// Blocking is set for a service that cannot assume its role, which
	// fails for certain; missing permissions may come from policies
	// outside the module.
	Blocking bool
	Text     string
	// Files are the files of the workload, the role and the role's
	// policies, so a check can keep to what a turn changed.
	Files []string
}

// serviceRoles are the arguments that hand a role to a service, by
// resource type, with the service principal that assumes it.
var serviceRoles = map[string][][2]string{
	"aws_lambda_function":               {{"role", "lambda.amazonaws.com"}},
	"aws_ecs_task_definition":           {{"execution_role_arn", "ecs-tasks.amazonaws.com"}, {"task_role_arn", "ecs-tasks.amazonaws.com"}},
	"aws_sfn_state_machine":             {{"role_arn", "states.amazonaws.com"}},
	"aws_iam_instance_profile":          {{"role", "ec2.amazonaws.com"}},
	"aws_codebuild_project":             {{"service_role", "codebuild.amazonaws.com"}},
	"aws_codepipeline":                  {{"role_arn", "codepipeline.amazonaws.com"}},
	"aws_glue_job":                      {{"role_arn", "glue.amazonaws.com"}},
	"aws_glue_crawler":                  {{"role", "glue.amazonaws.com"}},
	"aws_cloudwatch_event_target":       {{"role_arn", "events.amazonaws.com"}},
	"aws_pipes_pipe":                    {{"role_arn", "pipes.amazonaws.com"}},
	"aws_eks_cluster":                   {{"role_arn", "eks.amazonaws.com"}},
	"aws_eks_node_group":                {{"node_role_arn", "ec2.amazonaws.com"}},
	"aws_eks_fargate_profile":           {{"pod_execution_role_arn", "eks-fargate-pods.amazonaws.com"}},
	"aws_flow_log":                      {{"iam_role_arn", "vpc-flow-logs.amazonaws.com"}},
	"aws_db_instance":                   {{"monitoring_role_arn", "monitoring.rds.amazonaws.com"}},
	"aws_rds_cluster_instance":          {{"monitoring_role_arn", "monitoring.rds.amazonaws.com"}},
	"aws_config_configuration_recorder": {{"role_arn", "config.amazonaws.com"}},
	"aws_backup_selection":              {{"iam_role_arn", "backup.amazonaws.com"}},
	"aws_cloudtrail":                    {{"cloud_watch_logs_role_arn", "cloudtrail.amazonaws.com"}},
	"aws_api_gateway_account":           {{"cloudwatch_role_arn", "apigateway.amazonaws.com"}},
	"aws_sagemaker_notebook_instance":   {{"role_arn", "sagemaker.amazonaws.com"}},
}

// Permissions Lambda needs from a function's execution role, from the
// AWS Lambda Developer Guide and the AWS managed policies it names.
var (
	sqsSourceActions      = []string{"sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:GetQueueAttributes"}
	kinesisSourceActions  = []string{"kinesis:DescribeStream", "kinesis:DescribeStreamSummary", "kinesis:GetRecords", "kinesis:GetShardIterator", "kinesis:ListShards"}
	dynamoStreamActions   = []string{"dynamodb:DescribeStream", "dynamodb:GetRecords", "dynamodb:GetShardIterator"}
	vpcCoreActions        = []string{"ec2:CreateNetworkInterface", "ec2:DescribeNetworkInterfaces", "ec2:DeleteNetworkInterface"}
	vpcAttachmentActions  = []string{"ec2:CreateNetworkInterface", "ec2:DescribeNetworkInterfaces", "ec2:DescribeSubnets", "ec2:DeleteNetworkInterface", "ec2:AssignPrivateIpAddresses", "ec2:UnassignPrivateIpAddresses"}
	ecrPullActions        = []string{"ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer"}
	secretsManagerActions = []string{"secretsmanager:GetSecretValue"}
	ssmParameterActions   = []string{"ssm:GetParameters"}
)

// Requirements checks what the module's workloads need from their roles:
// that the service may assume the role, and the permissions the service
// needs for what the configuration asks of it (event sources, a VPC, a
// dead-letter queue, logs, images and secrets of ECS tasks).
func (m *Model) Requirements() []Requirement {
	l := m.l
	var out []Requirement
	files := func(workload *Object, p *Principal) []string {
		set := map[string]bool{workload.File: true, p.File: true}
		for _, s := range p.Identity {
			addr, _, _ := strings.Cut(s.Source, ",")
			addr, _, _ = strings.Cut(addr, " ")
			if o, ok := m.Objects[addr]; ok {
				set[o.File] = true
			}
		}
		var fs []string
		for f := range set {
			if f != "" {
				fs = append(fs, f)
			}
		}
		sort.Strings(fs)
		return fs
	}
	// need reports the actions a principal may not do on a target.
	need := func(workload *Object, p *Principal, actions []string, target Target, why string) {
		var missing []string
		for _, a := range actions {
			if Evaluate(p, a, target).Verdict == "denied" || Evaluate(p, a, target).Verdict == "explicit-deny" {
				missing = append(missing, a)
			}
		}
		if len(missing) == 0 {
			return
		}
		on := "every resource"
		if target.ARN != "*" {
			on = m.Name(target.ARN)
			if target.Address != "" {
				on = target.Address
			}
		}
		out = append(out, Requirement{Address: workload.Address, Role: p.Address, Files: files(workload, p),
			Text: fmt.Sprintf("%s: %s may not %s on %s, which %s. Grant it in the role's policy, unless a policy outside this module does.",
				workload.Address, p.Address, strings.Join(missing, ", "), on, why)})
	}
	addrs := make([]string, 0, len(m.Objects))
	for a := range m.Objects {
		addrs = append(addrs, a)
	}
	sort.Strings(addrs)
	for _, addr := range addrs {
		o := m.Objects[addr]
		for _, sr := range serviceRoles[o.Type] {
			value, ok := stringValue(o, sr[0])
			if !ok {
				continue
			}
			p := m.roleFor(value)
			if p == nil {
				continue
			}
			if Trusts(p, sr[1]) == "denied" {
				out = append(out, Requirement{Address: o.Address, Role: p.Address, Blocking: true, Files: files(o, p),
					Text: fmt.Sprintf("%s hands %s to %s, but the role's trust policy does not let that service assume it: allow sts:AssumeRole for Service %s.",
						o.Address, p.Address, sr[1], sr[1])})
			}
		}
		switch o.Type {
		case "aws_lambda_function":
			p := m.roleOf(o, "role")
			if p == nil {
				continue
			}
			name, _ := stringValue(o, "function_name")
			group := "/aws/lambda/" + name
			if lg, ok := l.nestedString(o.Address, "logging_config", "log_group"); ok {
				group = lg
			}
			stream := Target{Address: "the log group " + group, ARN: "arn:aws:logs:" + m.Region + ":" + m.Account + ":log-group:" + group + ":log-stream:" + hole("log stream")}
			need(o, p, []string{"logs:PutLogEvents"}, stream, "the function needs to write its logs")
			if subnets, ok := l.nestedList(o.Address, "vpc_config", "subnet_ids"); ok && len(subnets) > 0 {
				// The guide lists six actions. Roles written against its
				// earlier list have only the three network interface
				// actions; only a missing one of those is reported.
				for _, core := range vpcCoreActions {
					if v := Evaluate(p, core, Target{ARN: "*"}).Verdict; v == "denied" || v == "explicit-deny" {
						need(o, p, vpcAttachmentActions, Target{ARN: "*"}, "Lambda needs on every resource to attach the function to its VPC")
						break
					}
				}
			}
			if dlq, ok := l.nestedString(o.Address, "dead_letter_config", "target_arn"); ok {
				if t, kind := m.objectByARN(dlq); t != nil {
					switch kind {
					case "aws_sqs_queue":
						need(o, p, []string{"sqs:SendMessage"}, t.Target(), "Lambda needs to send failed events to the dead-letter queue")
					case "aws_sns_topic":
						need(o, p, []string{"sns:Publish"}, t.Target(), "Lambda needs to send failed events to the dead-letter topic")
					}
				}
			}
		case "aws_lambda_event_source_mapping":
			fn, _ := stringValue(o, "function_name")
			f := m.functionFor(fn)
			if f == nil {
				continue
			}
			p := m.roleOf(f, "role")
			if p == nil {
				continue
			}
			src, ok := stringValue(o, "event_source_arn")
			if !ok {
				continue
			}
			t, kind := m.objectByARN(src)
			switch {
			case t != nil && kind == "aws_sqs_queue":
				need(o, p, sqsSourceActions, t.Target(), "Lambda needs to read from the queue")
				if k := m.keyOf(t, "kms_master_key_id"); k != nil {
					need(o, p, []string{"kms:Decrypt"}, k.Target(), "Lambda needs to read the encrypted queue")
				}
			case t != nil && kind == "aws_kinesis_stream":
				need(o, p, kinesisSourceActions, t.Target(), "Lambda needs to read from the stream")
			case t != nil && kind == "aws_dynamodb_table" && strings.Contains(src, "/stream/"):
				target := t.Target()
				target.ARN = src
				need(o, p, dynamoStreamActions, target, "Lambda needs to read the table's stream")
				need(o, p, []string{"dynamodb:ListStreams"}, Target{ARN: "*"}, "Lambda needs to find the table's stream")
			}
		case "aws_ecs_task_definition":
			p := m.roleOf(o, "execution_role_arn")
			if p == nil {
				continue
			}
			text, ok := stringValue(o, "container_definitions")
			if !ok {
				continue
			}
			m.ecsNeeds(o, p, text, need)
		}
	}
	out = append(out, m.integrations()...)
	return out
}

// ecsNeeds checks what the ECS agent needs from a task's execution role
// for its containers: pulling images from ECR, writing awslogs logs, and
// reading the secrets it injects.
func (m *Model) ecsNeeds(o *Object, p *Principal, text string, need func(*Object, *Principal, []string, Target, string)) {
	var defs []struct {
		Image            string `json:"image"`
		LogConfiguration *struct {
			LogDriver string            `json:"logDriver"`
			Options   map[string]string `json:"options"`
		} `json:"logConfiguration"`
		Secrets []struct {
			ValueFrom string `json:"valueFrom"`
		} `json:"secrets"`
	}
	if json.Unmarshal([]byte(text), &defs) != nil {
		return
	}
	pulled := false
	for _, d := range defs {
		if repo := m.repositoryOf(d.Image); repo != nil {
			if !pulled {
				need(o, p, []string{"ecr:GetAuthorizationToken"}, Target{ARN: "*"}, "the ECS agent needs on every resource to log in to ECR")
				pulled = true
			}
			need(o, p, ecrPullActions, repo.Target(), "the ECS agent needs to pull the image")
		}
		if d.LogConfiguration != nil && d.LogConfiguration.LogDriver == "awslogs" {
			if g := d.LogConfiguration.Options["awslogs-group"]; g != "" {
				stream := Target{Address: "the log group " + g, ARN: "arn:aws:logs:" + m.Region + ":" + m.Account + ":log-group:" + g + ":log-stream:" + hole("log stream")}
				need(o, p, []string{"logs:PutLogEvents"}, stream, "the ECS agent needs to write the container's logs")
			}
		}
		for _, s := range d.Secrets {
			t, kind := m.objectByARN(s.ValueFrom)
			if t == nil {
				continue
			}
			switch kind {
			case "aws_secretsmanager_secret":
				need(o, p, secretsManagerActions, t.Target(), "the ECS agent needs to inject the secret")
				if k := m.keyOf(t, "kms_key_id"); k != nil {
					need(o, p, []string{"kms:Decrypt"}, k.Target(), "the ECS agent needs to decrypt the secret")
				}
			case "aws_ssm_parameter":
				need(o, p, ssmParameterActions, t.Target(), "the ECS agent needs to inject the parameter")
				if k := m.keyOf(t, "key_id"); k != nil {
					need(o, p, []string{"kms:Decrypt"}, k.Target(), "the ECS agent needs to decrypt the parameter")
				}
			}
		}
	}
}

// stringValue is an object's argument when it is a known string.
func stringValue(o *Object, attr string) (string, bool) {
	v, ok := o.Values[attr]
	if !ok || v.IsNull() || !v.IsKnown() || v.Type().FriendlyName() != "string" {
		return "", false
	}
	return v.AsString(), true
}

// roleFor finds the role a value names, by ARN or by name.
func (m *Model) roleFor(value string) *Principal {
	for _, p := range m.Principals {
		if p.Kind == "role" && (p.ARN == value || p.Name == value) {
			return p
		}
	}
	return nil
}

func (m *Model) roleOf(o *Object, attr string) *Principal {
	v, ok := stringValue(o, attr)
	if !ok {
		return nil
	}
	return m.roleFor(v)
}

// functionFor finds a function by name or ARN.
func (m *Model) functionFor(value string) *Object {
	for _, o := range m.Objects {
		if o.Type != "aws_lambda_function" {
			continue
		}
		name, _ := stringValue(o, "function_name")
		if value == name || value == o.ARN || strings.HasPrefix(value, o.ARN+":") || strings.Contains(value, "/functions/"+o.ARN+"/invocations") {
			return o
		}
	}
	return nil
}

// objectByARN finds the object an ARN names, or whose part it names.
func (m *Model) objectByARN(arn string) (*Object, string) {
	var best *Object
	for _, o := range m.Objects {
		if o.ARN == "" || HasHole(o.ARN) && strings.HasPrefix(o.ARN, holeOpen) {
			continue
		}
		if arn == o.ARN || strings.HasPrefix(arn, o.ARN+"/") || strings.HasPrefix(arn, o.ARN+":") {
			if best == nil || len(o.ARN) > len(best.ARN) {
				best = o
			}
		}
	}
	if best == nil {
		return nil, ""
	}
	return best, best.Type
}

// keyOf finds the KMS key of the module an argument of an object names.
func (m *Model) keyOf(o *Object, attr string) *Object {
	v, ok := stringValue(o, attr)
	if !ok {
		return nil
	}
	for _, k := range m.Objects {
		if k.Type != "aws_kms_key" {
			continue
		}
		if v == k.ARN || v == m.l.symbolicOf(k.Address, "key_id") || v == m.l.symbolicOf(k.Address, "id") {
			return k
		}
	}
	return nil
}

// repositoryOf finds the ECR repository of the module an image is pulled
// from, by its URL or by a reference to it.
func (m *Model) repositoryOf(image string) *Object {
	for _, o := range m.Objects {
		if o.Type != "aws_ecr_repository" {
			continue
		}
		if strings.Contains(image, hole(o.Address+".repository_url")) {
			return o
		}
		if name, ok := stringValue(o, "name"); ok && strings.Contains(image, ".dkr.ecr.") && strings.Contains(image, "/"+name+":") || ok && strings.HasSuffix(image, "/"+name) && strings.Contains(image, ".dkr.ecr.") {
			return o
		}
	}
	return nil
}

// Workloads counts the objects whose roles Requirements checks.
func (m *Model) Workloads() int {
	n := 0
	for _, o := range m.Objects {
		if _, ok := serviceRoles[o.Type]; ok || o.Type == "aws_lambda_event_source_mapping" || integrationTypes[o.Type] {
			n++
		}
	}
	return n
}

// integrationTypes are the resources that set up a delivery between
// services, which integrations checks.
var integrationTypes = map[string]bool{
	"aws_s3_bucket_notification": true, "aws_sns_topic_subscription": true, "aws_cloudwatch_event_target": true,
	"aws_apigatewayv2_integration": true, "aws_api_gateway_integration": true, "aws_cloudwatch_log_subscription_filter": true,
	"aws_lb_target_group_attachment": true,
}
