package iamsim

import (
	"fmt"
	"sort"
	"strings"
)

// ServiceMay says whether the resource policies of a target let an AWS
// service principal, such as s3.amazonaws.com, do an action on it:
// allowed, conditional, unknown, explicit-deny or denied. A service has
// no identity policies; a KMS key's policy must name the service itself.
func ServiceMay(service, action string, t Target) string {
	named := func(s Statement, _ bool) outcome {
		best := oNo
		for _, pr := range s.Principals {
			switch {
			case pr == "*" || pr == "Service:"+service:
				return oYes
			case strings.HasPrefix(pr, "Service:") && HasHole(pr):
				best = oMaybe
			}
		}
		return best
	}
	for _, s := range t.Policies {
		if strings.EqualFold(s.Effect, "Deny") && actionMatches(s, action) && len(s.Conditions) == 0 &&
			resourceMatches(s, t.ARN) == oYes && named(s, true) == oYes {
			return "explicit-deny"
		}
	}
	o := allows(t.Policies, action, t.ARN, named).o
	if t.PolicyUnknown && o < oMaybe {
		o = oMaybe
	}
	return map[outcome]string{oYes: "allowed", oCond: "conditional", oMaybe: "unknown", oNo: "denied"}[o]
}

// integrations checks the deliveries between services the configuration
// sets up: each needs the receiving resource's policy to let the sending
// service in, or nothing arrives. The principals and actions follow the
// AWS documentation of S3 event notifications, SNS subscriptions,
// EventBridge targets, API Gateway, CloudWatch Logs subscription filters
// and Lambda targets of load balancers.
func (m *Model) integrations() []Requirement {
	var out []Requirement
	addrs := make([]string, 0, len(m.Objects))
	for a := range m.Objects {
		addrs = append(addrs, a)
	}
	sort.Strings(addrs)
	for _, addr := range addrs {
		o := m.Objects[addr]
		switch o.Type {
		case "aws_s3_bucket_notification":
			name, _ := stringValue(o, "bucket")
			bucket := m.objectNamed("aws_s3_bucket", name)
			source := "the bucket's ARN"
			if bucket != nil {
				source = bucket.Address + ".arn"
			}
			for kind, attr := range map[string]string{"lambda_function": "lambda_function_arn", "queue": "queue_arn", "topic": "topic_arn"} {
				for _, arn := range m.l.nestedAll(o.Address, kind, attr) {
					if t := m.receiver(arn); t != nil {
						out = append(out, m.deliver(o, "s3.amazonaws.com", source, t, "the bucket's events never reach it")...)
					}
				}
			}
		case "aws_sns_topic_subscription":
			protocol, _ := stringValue(o, "protocol")
			endpoint, _ := stringValue(o, "endpoint")
			topic, _ := stringValue(o, "topic_arn")
			source := "the topic's ARN"
			if t, _ := m.objectByARN(topic); t != nil {
				source = t.Address + ".arn"
			}
			if t := m.receiver(endpoint); t != nil && (protocol == "sqs" && t.Type == "aws_sqs_queue" || protocol == "lambda" && t.Type == "aws_lambda_function") {
				out = append(out, m.deliver(o, "sns.amazonaws.com", source, t, "messages published to the topic never reach it")...)
			}
		case "aws_cloudwatch_event_target":
			arn, _ := stringValue(o, "arn")
			t := m.receiver(arn)
			if t == nil {
				continue
			}
			rule, _ := stringValue(o, "rule")
			source := "the rule's ARN"
			if r := m.objectNamed("aws_cloudwatch_event_rule", rule); r != nil {
				source = r.Address + ".arn"
			}
			// With a role, EventBridge uses the role's permissions instead
			// of the target's resource policy.
			if role := m.roleOf(o, "role_arn"); role != nil {
				action := deliveryAction(t.Type)
				if action != "" {
					if v := Evaluate(role, action, t.Target()).Verdict; v == "denied" || v == "explicit-deny" {
						out = append(out, Requirement{Address: o.Address, Role: role.Address, Files: m.filesOf(o, t),
							Text: fmt.Sprintf("%s: its role %s may not %s on %s, so the rule's events never reach it; grant it in the role's policy.", o.Address, role.Address, action, t.Address)})
					}
				}
				continue
			}
			out = append(out, m.deliver(o, "events.amazonaws.com", source, t, "the rule's events never reach it")...)
		case "aws_apigatewayv2_integration", "aws_api_gateway_integration":
			attr := "integration_uri"
			if o.Type == "aws_api_gateway_integration" {
				attr = "uri"
			}
			if _, withRole := o.Values["credentials_arn"]; withRole {
				continue
			}
			if _, withRole := o.Values["credentials"]; withRole {
				continue
			}
			uri, _ := stringValue(o, attr)
			if f := m.functionFor(uri); f != nil {
				out = append(out, m.deliver(o, "apigateway.amazonaws.com", "the API's execution ARN", f, "requests through the API fail")...)
			}
		case "aws_cloudwatch_log_subscription_filter":
			dest, _ := stringValue(o, "destination_arn")
			if f := m.functionFor(dest); f != nil {
				group, _ := stringValue(o, "log_group_name")
				source := "the log group's ARN"
				if g := m.objectNamed("aws_cloudwatch_log_group", group); g != nil {
					source = g.Address + ".arn"
				}
				out = append(out, m.deliver(o, "logs.amazonaws.com", source, f, "the log events never reach it")...)
			}
		case "aws_lb_target_group_attachment":
			id, _ := stringValue(o, "target_id")
			if f := m.functionFor(id); f != nil {
				tg, _ := stringValue(o, "target_group_arn")
				source := "the target group's ARN"
				if t, _ := m.objectByARN(tg); t != nil {
					source = t.Address + ".arn"
				}
				out = append(out, m.deliver(o, "elasticloadbalancing.amazonaws.com", source, f, "requests to the target group fail")...)
			}
		}
	}
	return out
}

// deliveryAction is what a service needs on a receiving resource.
func deliveryAction(typ string) string {
	switch typ {
	case "aws_lambda_function":
		return "lambda:InvokeFunction"
	case "aws_sqs_queue":
		return "sqs:SendMessage"
	case "aws_sns_topic":
		return "sns:Publish"
	}
	return ""
}

// deliver checks that a service may deliver to a receiving resource, and
// for S3 into an encrypted queue or topic, that it may use the key.
func (m *Model) deliver(workload *Object, service, source string, t *Object, consequence string) []Requirement {
	action := deliveryAction(t.Type)
	if action == "" {
		return nil
	}
	var out []Requirement
	if v := ServiceMay(service, action, t.Target()); v == "denied" || v == "explicit-deny" {
		var fix string
		switch t.Type {
		case "aws_lambda_function":
			fix = fmt.Sprintf("add an aws_lambda_permission for %s with principal = %q and source_arn = %s", t.Address, service, source)
		case "aws_sqs_queue":
			fix = fmt.Sprintf("allow %s sqs:SendMessage in the queue policy of %s, on condition that aws:SourceArn is %s", service, t.Address, source)
		case "aws_sns_topic":
			fix = fmt.Sprintf("allow %s sns:Publish in the topic policy of %s, on condition that aws:SourceArn is %s", service, t.Address, source)
		}
		out = append(out, Requirement{Address: workload.Address, Files: m.filesOf(workload, t),
			Text: fmt.Sprintf("%s: %s may not %s on %s, so %s; %s.", workload.Address, service, action, t.Address, consequence, fix)})
	}
	if service == "s3.amazonaws.com" && (t.Type == "aws_sqs_queue" || t.Type == "aws_sns_topic") {
		if k := m.keyOf(t, "kms_master_key_id"); k != nil {
			var missing []string
			for _, a := range []string{"kms:GenerateDataKey", "kms:Decrypt"} {
				if v := ServiceMay(service, a, k.Target()); v == "denied" || v == "explicit-deny" {
					missing = append(missing, a)
				}
			}
			if len(missing) > 0 {
				out = append(out, Requirement{Address: workload.Address, Files: m.filesOf(workload, k),
					Text: fmt.Sprintf("%s: %s is encrypted with %s, whose key policy does not let %s %s, so the bucket's events never reach it; allow them in the key policy.",
						workload.Address, t.Address, k.Address, service, strings.Join(missing, " and "))})
			}
		}
	}
	return out
}

// receiver finds the function, queue or topic an ARN names.
func (m *Model) receiver(arn string) *Object {
	if f := m.functionFor(arn); f != nil {
		return f
	}
	if t, kind := m.objectByARN(arn); t != nil && (kind == "aws_sqs_queue" || kind == "aws_sns_topic") {
		return t
	}
	return nil
}

// objectNamed finds an object of a type by its name or id.
func (m *Model) objectNamed(typ, value string) *Object {
	if value == "" {
		return nil
	}
	for _, o := range m.Objects {
		if o.Type != typ {
			continue
		}
		for _, attr := range []string{"name", "id", "arn", nameAttrs[typ]} {
			if attr != "" && m.l.symbolicOf(o.Address, attr) == value {
				return o
			}
		}
	}
	return nil
}

// filesOf names the files of a workload, its receiving resource and the
// resource policies on it.
func (m *Model) filesOf(workload, t *Object) []string {
	set := map[string]bool{workload.File: true, t.File: true}
	for _, s := range t.Policies {
		addr, _, _ := strings.Cut(s.Source, ",")
		if o, ok := m.Objects[addr]; ok {
			set[o.File] = true
		}
	}
	var out []string
	for f := range set {
		if f != "" {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}
